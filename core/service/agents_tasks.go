// agents_tasks.go 任務佇列:型別、排任務、列出/取得、狀態變更存檔、取消、重新排隊,以及 Issue 指派自動排任務

package service

import (
	"errors"
	"fmt"
	"strings"

	"omixor-core/model"
	"omixor-core/store"
)

// ================= 任務 =================

// TaskInput 派任務
type TaskInput struct {
	AgentID      string   `json:"agentId"`
	Title        string   `json:"title"`
	Instructions string   `json:"instructions"`
	Priority     string   `json:"priority"`
	Links        []string `json:"links"`
	// Issue 選填:這筆任務要連到的 Issue(key 或內部 id);呼叫者要看得到它。解析成內部 id 放在 Links 最前面(和 Issue 指派自動排的任務一樣)
	Issue string `json:"issue,omitempty"`
	// Author 任務的建立者署名;只有伺服器管理員(例如 omixor-web 內建核心)給的才算數,其他人一律是自己的 email
	Author string `json:"author,omitempty"`
}

// TaskFilter 列任務的條件:AgentID 空 = 全部角色;Status 空或 all = 全部,open = 未結束,或單一狀態;
// ReportTo 不空 = 只列依組織鏈回報給這個節點的任務(me、user:<email>、agent:<角色 id>;見 chain.go)
type TaskFilter struct {
	AgentID  string `json:"agentId,omitempty"`
	Status   string `json:"status,omitempty"`
	ReportTo string `json:"reportTo,omitempty"`
	// Origin 待領取與進行中的任務附上依呼叫者算的來源(model.TaskOrigin;給 omixor-runner)
	Origin bool `json:"origin,omitempty"`
}

// TaskReport 回報任務;nil 表示沒給
type TaskReport struct {
	Status *string  `json:"status,omitempty"`
	Result *string  `json:"result,omitempty"`
	Note   *string  `json:"note,omitempty"`
	Links  []string `json:"links,omitempty"`
	// FromRole 人回報的文字其實是角色寫的(runner 代角色回報失敗時的退路):來源記成角色
	FromRole bool `json:"fromRole,omitempty"`
}

// ClaimInput 領取任務:TaskID 空 = 領該角色最優先、最早的待領取任務
type ClaimInput struct {
	AgentID string `json:"agentId"`
	TaskID  string `json:"taskId,omitempty"`
	// Origin 回傳的任務附上來源(同 TaskFilter.Origin;只用在指定任務的領取)
	Origin bool `json:"origin,omitempty"`
	// OwnerOnly 能碰檔案的執行:發出的角色憑證讀不到別人寫的內文(領取時涵蓋到的除外;restricted.go)
	OwnerOnly bool `json:"ownerOnly,omitempty"`
}

// ClaimResult 領取結果;沒有可領的任務時 Task 與 Credential 都是 nil
type ClaimResult struct {
	Agent      *model.Agent      `json:"agent,omitempty"`
	Task       *model.AgentTask  `json:"task"`
	Credential *model.AgentGrant `json:"credential,omitempty"`
	// AutoPostsResult 這個 server 在任務完成時會自己把結果貼到連到的 Issue(子項任務除外,見 noteTaskResult)。
	// runner 靠它決定要不要叫角色自己留言:舊 server 沒有這個欄位,不會貼
	AutoPostsResult bool `json:"autoPostsResult,omitempty"`
}

func priorityRank(p string) int {
	for i, v := range model.IssuePriorities {
		if v == p {
			return i
		}
	}
	return len(model.IssuePriorities)
}

// insertTask 排一筆新任務(呼叫端要拿著 agents.mu);by 是建立者的 actor id(系統署名用 model.SystemActor*)
func (s *Service) insertTask(org string, g *model.Agent, title, instructions, priority, by string, links []string) (*model.AgentTask, error) {
	return s.insertTaskFor(org, g, title, instructions, priority, by, links, nil)
}

// insertTaskFor 同 insertTask,多一個例行任務的 id(例行任務排的任務才有)
func (s *Service) insertTaskFor(org string, g *model.Agent, title, instructions, priority, by string, links []string, routineID *string) (*model.AgentTask, error) {
	if priority == "" {
		priority = "normal"
	}
	if !model.OneOf(priority, model.IssuePriorities) {
		return nil, fail(400, "priority 必須是 %s 之一", strings.Join(model.IssuePriorities, "、"))
	}
	now := s.mt()
	t := model.AgentTask{Title: title, Instructions: instructions, AgentID: g.ID, Status: "queued", Priority: priority,
		CreatedBy: by, RoutineID: routineID, CreatedAt: now, UpdatedAt: now, Links: model.CleanLabels(links), Notes: []model.AgentTaskNote{}}
	saved, err := s.Store.CreateAgentTask(org, t)
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

// AssignTask 派任務給角色:組織管理員可以派給任何角色;一般成員要組織鏈上有 user:<自己> → agent:<目標> 的邊
// (否則 403,訊息說明可以派給誰),任務說明開頭寫上那條邊的 label(見 chain.go)
func (s *Service) AssignTask(p *model.Principal, org string, in TaskInput) (*model.AgentTask, error) {
	role, err := s.orgRole(p, org)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, fail(400, "要給任務標題")
	}
	g, err := s.mustAgent(org, in.AgentID)
	if err != nil {
		return nil, err
	}
	instructions, labelWriter := in.Instructions, ""
	if role != "admin" {
		label, err := s.memberAssign(p, org, g)
		if err != nil {
			return nil, err
		}
		instructions = model.LabeledInstructions(label, instructions)
		if l := strings.TrimSpace(label); l != "" && l != model.DefaultChainLabel { // 組織鏈邊上的文字是別人寫的,會進任務說明
			labelWriter = model.SystemActorChain
		}
	}
	by, err := s.ResolveAuthor(p, org, in.Author, AuthorIgnore) // 伺服器管理員可代角色與系統署名;其他人一律是自己
	if err != nil {
		return nil, err
	}
	links, err := s.taskIssueLinks(p, org, in)
	if err != nil {
		return nil, err
	}
	s.agents.mu.Lock()
	defer s.agents.mu.Unlock()
	t, err := s.insertTask(org, g, title, instructions, in.Priority, by.ID, links)
	if err != nil {
		return nil, err
	}
	writers := []string{s.originWriter(p, org)}
	if labelWriter != "" {
		writers = append(writers, labelWriter)
	}
	s.recordTaskOrigin(org, *t, writers...)
	s.Audit(p, "agent.task.assign", org, map[string]any{"task": t.ID, "agent": g.ID})
	return s.presentTask(t)
}

// taskIssueLinks 派任務的 links:in.Issue 有給就解析成內部 id 放最前面,後面接 in.Links。
// Issue 不存在、在垃圾桶裡、或呼叫者看不到(受限專案)都回 issueNotFound(404,機器碼 IssueNotFoundCode),任務不建立
func (s *Service) taskIssueLinks(p *model.Principal, org string, in TaskInput) ([]string, error) {
	ref := strings.TrimSpace(in.Issue)
	if ref == "" {
		return in.Links, nil
	}
	id, err := s.ResolveIssueID(p, org, ref)
	if err != nil {
		return nil, err
	}
	if _, err := s.Store.GetIssue(org, id); errors.Is(err, store.ErrNotFound) { // ResolveIssueID 含垃圾桶;只能連到還在的 Issue
		return nil, issueNotFound(ref)
	} else if err != nil {
		return nil, err
	}
	return append([]string{id}, in.Links...), nil
}

func (s *Service) findTask(org, id string) (*model.AgentTask, error) {
	t, err := s.Store.GetAgentTask(org, strings.ToUpper(strings.TrimSpace(id)))
	if errors.Is(err, store.ErrNotFound) {
		return nil, fail(404, "找不到任務 %s", id)
	}
	return t, err
}

// ListAgentTasks 列任務(新的在前)。角色身分只列自己的
func (s *Service) ListAgentTasks(p *model.Principal, org string, f TaskFilter) ([]model.AgentTask, error) {
	if err := s.viewer(p, org); err != nil {
		return nil, err
	}
	agentID := strings.TrimSpace(f.AgentID)
	reportTo := "" // 回報對象的 actor id(嚴格解析,查詢前就解析好)
	if strings.TrimSpace(f.ReportTo) != "" {
		n, err := s.reportToActor(p, org, f.ReportTo)
		if err != nil {
			return nil, err
		}
		reportTo = n
	}
	if p.Agent != nil && reportTo != "" { // 角色身分只能查回報給自己的(它委派出去的任務)
		me, err := s.agentActorID(org, p.Agent.AgentID)
		if err != nil {
			return nil, err
		}
		if reportTo != me {
			return nil, fail(403, "角色身分只能查回報給自己的任務")
		}
		agentID = ""
	} else if p.Agent != nil {
		agentID = p.Agent.AgentID
	} else if agentID != "" {
		g, err := s.mustAgent(org, agentID)
		if err != nil {
			return nil, err
		}
		agentID = g.ID
	}
	st := strings.TrimSpace(f.Status)
	if st != "" && st != "all" && st != "open" && !model.OneOf(st, model.AgentTaskStatuses) {
		return nil, fail(400, "status 不正確:%s", st)
	}
	all, err := s.Store.ListAgentTasks(org)
	if err != nil {
		return nil, err
	}
	out := []model.AgentTask{}
	for _, t := range all {
		if agentID != "" && t.AgentID != agentID {
			continue
		}
		if reportTo != "" && (t.CreatedBy != reportTo || !reportedTo(t)) {
			continue
		}
		switch st {
		case "", "all":
		case "open":
			if !model.TaskIsOpen(t.Status) {
				continue
			}
		default:
			if t.Status != st {
				continue
			}
		}
		out = append(out, t)
	}
	acc, err := s.newProjectAccess(p, org)
	if err != nil {
		return nil, err
	}
	if out, err = acc.FilterTasks(out); err != nil { // 連到看不到的專案的 Issue 的任務不列(任務標題與說明帶有 Issue 的標題與內文)
		return nil, err
	}
	if f.Origin {
		if err := s.attachOrigins(p, org, out); err != nil {
			return nil, err
		}
	}
	return s.presentTasks(s.restrictTasks(p, org, out))
}

// reportToActor reportTo 篩選的輸入 → actor id:me = 呼叫者(角色身分 = 它自己的角色);其餘用嚴格解析器(人或角色;找不到 400)
func (s *Service) reportToActor(p *model.Principal, org, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if strings.EqualFold(raw, "me") {
		if p.Agent != nil {
			return s.agentActorID(org, p.Agent.AgentID)
		}
		return s.callerActorID(p, org)
	}
	ref, err := s.ResolveWho(p, org, raw, WantPeople)
	if err != nil {
		return "", err
	}
	return ref.ID, nil
}

// GetAgentTask 取一筆任務(角色身分只能取自己的;不是自己的一律 404,不洩漏存在與否)
func (s *Service) GetAgentTask(p *model.Principal, org, id string) (*model.AgentTask, error) {
	if err := s.viewer(p, org); err != nil {
		return nil, err
	}
	t, err := s.findTask(org, id)
	if err != nil {
		return nil, err
	}
	if p.Agent != nil && t.AgentID != p.Agent.AgentID {
		return nil, fail(404, "找不到任務 %s", id)
	}
	acc, err := s.newProjectAccess(p, org)
	if err != nil {
		return nil, err
	}
	if hidden, err := acc.TaskHidden(t); err != nil {
		return nil, err
	} else if hidden {
		return nil, fail(404, "找不到任務 %s", id)
	}
	return s.presentTask(s.restrictTask(p, org, t))
}

// saveTaskChange 套用修改並存檔:狀態變了補領取/完成時間;離開 inProgress 就作廢憑證(呼叫端要拿著 agents.mu)
func (s *Service) saveTaskChange(org string, before model.AgentTask, change func(*model.AgentTask)) (*model.AgentTask, error) {
	t := before.Clone()
	change(&t)
	if t.Status != before.Status {
		now := s.mt()
		if t.Status == "inProgress" && t.ClaimedAt == nil {
			t.ClaimedAt = &now
		}
		if t.Status == "done" || t.Status == "canceled" {
			t.CompletedAt = &now
		} else {
			t.CompletedAt = nil
		}
	}
	t.UpdatedAt = s.mt()
	if t.Status != "inProgress" { // 離開進行中:鎖一併解開
		t.LockedUntil, t.ClaimedBy = nil, ""
	}
	if err := s.Store.UpdateAgentTask(org, t); err != nil {
		return nil, err
	}
	if t.Status != "inProgress" {
		if err := s.Store.DeleteAgentCredentials(org, t.ID, ""); err != nil {
			return nil, err
		}
	}
	if before.Status == "inProgress" && t.Status != "inProgress" { // 由子項產生的任務:結果回寫子項(issue_items_task.go)
		s.syncItemFromTask(org, before, t)
	}
	return &t, nil
}

// CancelTask 取消未結束的任務(組織管理員);憑證作廢
func (s *Service) CancelTask(p *model.Principal, org, id string) (*model.AgentTask, error) {
	if err := s.needOrgAdmin(p, org); err != nil {
		return nil, err
	}
	s.agents.mu.Lock()
	defer s.agents.mu.Unlock()
	t, err := s.findTask(org, id)
	if err != nil {
		return nil, err
	}
	if !model.TaskIsOpen(t.Status) {
		return nil, fail(409, "%s 已經%s,不能取消", t.ID, model.TaskStatusLabel(t.Status))
	}
	u, err := s.saveTaskChange(org, *t, func(x *model.AgentTask) { x.Status = "canceled" })
	if err == nil {
		s.Audit(p, "agent.task.cancel", org, map[string]any{"task": t.ID})
	}
	return s.presentTaskErr(u, err)
}

// RequeueTask 把任務重新排回待領取(組織管理員;已完成、已取消的也可以);憑證作廢
func (s *Service) RequeueTask(p *model.Principal, org, id string) (*model.AgentTask, error) {
	if err := s.needOrgAdmin(p, org); err != nil {
		return nil, err
	}
	s.agents.mu.Lock()
	defer s.agents.mu.Unlock()
	t, err := s.findTask(org, id)
	if err != nil {
		return nil, err
	}
	if t.Status == "queued" {
		return s.presentTask(t)
	}
	u, err := s.saveTaskChange(org, *t, func(x *model.AgentTask) { x.Status = "queued" })
	if err == nil {
		s.extendTaskOrigin(org, *t, *u) // 沒帶內容
		s.Audit(p, "agent.task.requeue", org, map[string]any{"task": t.ID})
	}
	return s.presentTaskErr(u, err)
}

// MaxTaskReplyRunes 人回覆「需要協助」任務的字數上限
const MaxTaskReplyRunes = 4000

// ReplyTask 人回覆「需要協助」(blocked)的任務:回覆以呼叫者本人署名記成備註,任務退回待領取(組織管理員;憑證作廢)。
// 角色下次領取時,備註會跟著任務一起交給它(agent_context、dispatch 的 task.notes)。只有 blocked 的任務能回覆
func (s *Service) ReplyTask(p *model.Principal, org, id, text string) (*model.AgentTask, error) {
	if err := s.needOrgAdmin(p, org); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, fail(400, "要寫回覆內容")
	}
	if tooLong(text, MaxTaskReplyRunes) {
		return nil, fail(400, "回覆太長(上限 %d 字)", MaxTaskReplyRunes)
	}
	by, err := s.callerActorID(p, org)
	if err != nil {
		return nil, err
	}
	s.agents.mu.Lock()
	defer s.agents.mu.Unlock()
	t, err := s.findTask(org, id)
	if err != nil {
		return nil, err
	}
	if t.Status != "blocked" {
		return nil, fail(409, "%s 目前是%s,不是需要協助,不能回覆", t.ID, model.TaskStatusLabel(t.Status))
	}
	u, err := s.saveTaskChange(org, *t, func(x *model.AgentTask) {
		x.Status = "queued"
		x.Notes = append(x.Notes, model.AgentTaskNote{ID: model.NewUUID(), Author: by, Text: text, At: s.mt()})
	})
	if err == nil {
		s.extendTaskOrigin(org, *t, *u, s.originWriter(p, org))
		s.Audit(p, "agent.task.reply", org, map[string]any{"task": t.ID})
	}
	return s.presentTaskErr(u, err)
}

// ================= Issue 指派觸發 =================

// resolveAssignee 把 Issue 的 assignee 換成角色 id;空白是不指派;角色不存在回 400
func (s *Service) resolveAssignee(org, assignee string) (string, error) {
	assignee = strings.TrimSpace(assignee)
	if assignee == "" {
		return "", nil
	}
	g, err := s.findAgent(org, assignee)
	if errors.Is(err, store.ErrNotFound) {
		return "", fail(400, "assignee 指定的角色不存在:%s", assignee)
	}
	if err != nil {
		return "", err
	}
	return g.ID, nil
}

func hasLink(links []string, id string) bool {
	for _, l := range links {
		if strings.EqualFold(l, id) {
			return true
		}
	}
	return false
}

// linksIssue 任務的相關連結有沒有指向這張 Issue:比對內部 id 與目前的 key;其他像 key 的連結(舊的 key、手動填的 ISS-<n>)
// 透過別名表解析後比對
func (s *Service) linksIssue(org string, links []string, i model.Issue) bool {
	if hasLink(links, i.ID) || (i.Key != "" && hasLink(links, i.Key)) {
		return true
	}
	for _, l := range links {
		if l = strings.TrimSpace(l); model.IsUUID(l) || model.IssueKeyNumber(l) == 0 {
			continue
		}
		if id, err := s.Store.ResolveIssueID(org, l); err == nil && id == i.ID {
			return true
		}
	}
	return false
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// syncAssignee Issue 的指派變了之後:舊角色還沒領取(queued)的這個 Issue 的任務取消(已在進行中的不動);
// 新角色(存在、active、Issue 還開著)沒有「未結束」的這個 Issue 的任務就排一筆。
// 失敗只記操作紀錄,不讓 Issue 的儲存失敗(Issue 已經存好,重試會重複建立)。
func (s *Service) syncAssignee(p *model.Principal, org string, issue model.Issue, old, by string) {
	s.agents.mu.Lock()
	defer s.agents.mu.Unlock()
	tasks, err := s.Store.ListAgentTasks(org)
	if err != nil {
		s.Audit(p, "issue.assign.error", org, map[string]any{"issue": issue.ID, "error": auditErrText(err)})
		return
	}
	if old != "" && old != issue.Assignee {
		s.cancelQueuedTasks(p, org, issue, old, tasks)
	}
	if issue.Assignee == "" || issue.Status != "open" {
		return
	}
	g, err := s.Store.GetAgent(org, issue.Assignee)
	if err != nil || !g.Active {
		return
	}
	tasks = s.dropItemTasks(org, tasks) // 由子項產生的任務不算「這張 Issue 的任務」(它處理的是子項)
	for _, t := range tasks {
		if t.AgentID == g.ID && model.TaskIsOpen(t.Status) && s.linksIssue(org, t.Links, issue) {
			return // 這個 Issue 已經有一筆未結束的任務,不重複排
		}
	}
	instr := fmt.Sprintf("請處理 Issue %s「%s」(優先度 %s)。\n\n%s\n\n用 issues(id: %s)讀完整內容與留言;處理完用 agent_task_report 回報這筆任務,結果寫在 result。"+
		"回報 done 時系統會自動把結果貼到這張 Issue 的留言,不要再自己留一次相同的內容。",
		issue.Display(), issue.Title, issue.Priority, truncRunes(strings.TrimSpace(issue.Body), 1000), issue.Display())
	byID, err := s.taskLegacyActorID(org, by) // 呼叫端給的署名(actor id 或舊字串)→ actor id
	if err != nil {
		s.Audit(p, "issue.assign.error", org, map[string]any{"issue": issue.ID, "error": auditErrText(err)})
		return
	}
	// 相關連結存內部 id(搬專案換 key 也不會失聯);標題與說明寫 key
	t, err := s.insertTask(org, g, fmt.Sprintf("處理 %s:%s", issue.Display(), issue.Title), instr, issue.Priority, byID, []string{issue.ID})
	if err != nil {
		s.Audit(p, "issue.assign.error", org, map[string]any{"issue": issue.ID, "error": auditErrText(err)})
		return
	}
	s.recordTaskOrigin(org, *t, s.originWriter(p, org)) // Issue 的內容是誰寫的,讀的時候由連結另外判斷
	s.Audit(p, "issue.assign", org, map[string]any{"issue": issue.ID, "agent": g.ID, "task": t.ID})
}

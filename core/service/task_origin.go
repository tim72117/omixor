package service

// task_origin.go 任務的來源:會進到角色執行裡的內容是誰寫的。omixor-runner 只自動執行「能證明只出自擁有者」的任務
// (有工作資料夾或 allowBash 的角色),判斷在 runner,這裡只提供事實。
//
// 紀錄(store.ContentOriginStore)= 寫入者名單 + 名單涵蓋的內容雜湊。讀的時候雜湊對不上就當沒有紀錄,所以:
// 沒在這裡明確登記或延續的路徑(角色委派、檢視回報、情境、子項、轉移、匯入、系統留言、舊版程式、之後新增的路徑)
// 一律是「不能證明」,不用逐一處理。寫入者記的是實際呼叫者,不是署名(伺服器管理員可以代署名)。
//
//	任務:AssignTask、Issue 指派、例行任務(排程與手動)建立紀錄;回覆、回報、放棄領取(附原因)延續並加上寫入者
//	Issue:人建立時建立紀錄;改標題、內文等與留言時延續。角色寫的算角色,不算驅動它的人
//	決定、事件:建立時建立紀錄,處理與更新時延續
//
// 沒帶內容的動作(重新排隊、只改狀態的回報、不附原因的放棄領取)不加寫入者。
// 角色寫的備註、結果、連結把角色記成寫入者(下次要人手動開始);同時記領取者。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sort"

	"omixor-core/model"
	"omixor-core/store"
)

const (
	originTask     = "task"
	originIssue    = "issue"
	originDecision = "decision"
	originIncident = "incident"
	// originMaxDepth 連結最多追幾層
	originMaxDepth = 3
)

func contentSeal(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// taskSeal 任務裡會進到執行的內容(不含狀態與領取欄位;t 是存放處的原值,不是 present 過的)
func taskSeal(t model.AgentTask) string {
	routine := ""
	if t.RoutineID != nil {
		routine = *t.RoutineID
	}
	notes := make([][3]string, len(t.Notes))
	for i, n := range t.Notes {
		notes[i] = [3]string{n.ID, n.Author, n.Text}
	}
	return contentSeal([]any{t.ID, t.AgentID, t.Title, t.Instructions, t.Result, t.CreatedBy, routine, append([]string{}, t.Links...), notes})
}

// issueSeal Issue 裡角色讀得到的內容(狀態、指派、優先度改了不影響)
func issueSeal(i model.Issue) string {
	comments := make([][3]string, len(i.Comments))
	for k, c := range i.Comments {
		comments[k] = [3]string{c.ID, c.Author, c.Text}
	}
	labels := append([]string{}, i.Labels...)
	sort.Strings(labels)
	return contentSeal([]any{i.ID, i.Title, i.Body, i.Source, i.Link, i.Repo, labels, comments})
}

// decisionSeal 決定裡的文字(來源 Issue 不算:由決定開出 Issue 只改指向)
func decisionSeal(d model.Decision) string {
	return contentSeal([]any{d.ID, d.Kind, decisionTexts(d), append([]string{}, d.Blocks...), d.CreatedBy, d.DecidedBy})
}

func incidentSeal(i model.Incident) string {
	events := make([][4]string, len(i.Timeline))
	for k, e := range i.Timeline {
		events[k] = [4]string{e.ID, e.Kind, e.ActorID, e.Text}
	}
	summary := ""
	if i.AISummary != nil {
		summary = *i.AISummary
	}
	return contentSeal([]any{i.ID, i.Title, i.Impact, summary, append([]string{}, i.Services...), append([]string{}, i.FollowUps...), events})
}

// originWriter 呼叫者的 actor id;解析不出來記成系統(不是任何人,所以不能證明)
func (s *Service) originWriter(p *model.Principal, org string) string {
	if id, err := s.callerActorID(p, org); err == nil && id != "" {
		return id
	}
	return model.SystemActorOmixor
}

// startOrigin 新內容的紀錄。寫失敗只記操作紀錄:沒有紀錄就是不能證明,不用讓呼叫失敗
func (s *Service) startOrigin(org, kind, ref, seal string, writers ...string) {
	s.saveOrigin(org, kind, ref, store.ContentOrigin{Seal: seal, Writers: writers})
}

// extendOrigin 內容從 oldSeal 變成 newSeal(可以相同),writers 是寫了內容的人(空字串略過:系統的固定備註、沒帶內容的動作)。
// newSeal 要由呼叫端用「改之前 + 這次的修改」算,不能重讀:同時間別的程式寫的東西才不會被記在這個人名下。
// 沒有紀錄、或紀錄對不上改之前的內容:維持不能證明
func (s *Service) extendOrigin(org, kind, ref, oldSeal, newSeal string, writers ...string) {
	o, err := s.Store.GetContentOrigin(org, kind, ref)
	if err != nil || o.Seal != oldSeal {
		return
	}
	for _, w := range writers {
		if w != "" && !slices.Contains(o.Writers, w) {
			o.Writers = append(o.Writers, w)
		}
	}
	o.Seal = newSeal
	s.saveOrigin(org, kind, ref, *o)
}

func (s *Service) saveOrigin(org, kind, ref string, o store.ContentOrigin) {
	if err := s.Store.SaveContentOrigin(org, kind, ref, o); err != nil {
		s.Audit(nil, "content.origin.error", org, map[string]any{"kind": kind, "ref": ref, "error": auditErrText(err)})
	}
}

// recordTaskOrigin 剛建立的任務(t 是存放處回傳的原值)
func (s *Service) recordTaskOrigin(org string, t model.AgentTask, writers ...string) {
	s.startOrigin(org, originTask, t.ID, taskSeal(t), writers...)
}

func (s *Service) extendTaskOrigin(org string, before, after model.AgentTask, writers ...string) {
	s.extendOrigin(org, originTask, after.ID, taskSeal(before), taskSeal(after), writers...)
}

// originJudge 一次請求裡依呼叫者(me)判斷任務來源
type originJudge struct {
	*contentReader
	me      string
	origins map[contentRef]*store.ContentOrigin
}

func (r *contentReader) judge(me string) *originJudge {
	return &originJudge{contentReader: r, me: me, origins: map[contentRef]*store.ContentOrigin{}}
}

// attachOrigins 替待領取、進行中的任務填 Origin(只給人;tasks 要是存放處的原值,present 之前)
func (s *Service) attachOrigins(p *model.Principal, org string, tasks []model.AgentTask) error {
	if p.Agent != nil {
		return nil
	}
	me, err := s.callerActorID(p, org)
	if err != nil {
		return err
	}
	r := s.newContentReader(org)
	j := r.judge(me)
	for i := range tasks {
		if tasks[i].Status != "queued" && tasks[i].Status != "inProgress" {
			continue
		}
		w := &contentWalk{r: r}
		o, err := j.origin(w, tasks[i])
		if err != nil {
			return err
		}
		tasks[i].Origin = &o
	}
	return nil
}

// origin 走訪 t 的內容(w 留下走到的內容)並判斷來源
func (j *originJudge) origin(w *contentWalk, t model.AgentTask) (model.TaskOrigin, error) {
	if err := w.walkTask(t); err != nil {
		return model.TaskOrigin{}, err
	}
	o, err := j.rootTask(t)
	if err != nil {
		return model.TaskOrigin{}, err
	}
	if o.Digest = w.digest(t); o.Digest == "" && o.Reason == "" { // 內容多到涵蓋不完:不能證明
		o = model.TaskOrigin{Reason: model.OriginLinked}
	}
	return o, nil
}

// writers 內容的寫入者;沒有紀錄或對不上回 nil
func (j *originJudge) writers(kind, ref, seal string) ([]string, error) {
	key := contentRef{kind, ref}
	o, ok := j.origins[key]
	if !ok {
		var err error
		if o, err = found(j.s.Store.GetContentOrigin(j.org, kind, ref)); err != nil {
			return nil, err
		}
		j.origins[key] = o
	}
	if o == nil || o.Seal != seal {
		return nil, nil
	}
	return o.Writers, nil
}

// onlyMe 寫入者只有呼叫者(例行排程另外算,routine 回報有沒有它)
func (j *originJudge) onlyMe(writers []string) (ok, routine bool) {
	if j.me == "" || len(writers) == 0 {
		return false, false
	}
	for _, w := range writers {
		switch w {
		case j.me:
		case model.SystemActorRoutine:
			routine = true
		default:
			return false, routine
		}
	}
	return true, routine
}

// mine 這份內容只出自呼叫者本人
func (j *originJudge) mine(kind, ref, seal string) (bool, error) {
	w, err := j.writers(kind, ref, seal)
	ok, routine := j.onlyMe(w)
	return err == nil && ok && !routine, err
}

func (j *originJudge) rootTask(t model.AgentTask) (model.TaskOrigin, error) {
	w, err := j.writers(originTask, t.ID, taskSeal(t))
	if err != nil || w == nil {
		return model.TaskOrigin{Reason: model.OriginUnknown}, err
	}
	ok, routine := j.onlyMe(w)
	if !ok {
		return model.TaskOrigin{Reason: model.OriginOthers}, nil
	}
	if ok, err := j.links(t.Links, 0); err != nil || !ok {
		return model.TaskOrigin{Reason: model.OriginLinked}, err
	}
	return model.TaskOrigin{Mine: !routine, Routine: routine}, nil
}

func (j *originJudge) links(list []string, depth int) (bool, error) {
	for _, l := range list {
		ref, err := j.classify(l)
		if err != nil {
			return false, err
		}
		if ok, err := j.linked(ref, depth); err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// linked 連到的內容能不能證明只出自呼叫者。頻道一律不行:訊息是大家寫的
// (例如 Mac app 的「提到你就回覆」任務,以本人名義派、內容是別人的訊息)
func (j *originJudge) linked(ref contentRef, depth int) (bool, error) {
	if ref.kind == refText {
		return true, nil
	}
	if depth >= originMaxDepth {
		return false, nil
	}
	switch ref.kind {
	case refTask:
		return j.linkedTask(ref.id, depth)
	case refIssue:
		return j.linkedIssue(ref.id)
	case refDecision:
		return j.linkedDecision(ref.id)
	case refIncident:
		return j.linkedIncident(ref.id, depth)
	}
	return false, nil
}

func (j *originJudge) linkedTask(id string, depth int) (bool, error) {
	t, err := j.task(id)
	if err != nil || t == nil {
		return false, err
	}
	if ok, err := j.mine(originTask, t.ID, taskSeal(*t)); err != nil || !ok {
		return false, err
	}
	return j.links(t.Links, depth+1)
}

// linkedIssue 內容只出自呼叫者:沒有子項(沒有寫入者紀錄),指到它的決定也都只出自呼叫者
func (j *originJudge) linkedIssue(id string) (bool, error) {
	i, err := j.issue(id)
	if err != nil || i == nil {
		return false, err
	}
	if ok, err := j.mine(originIssue, i.ID, issueSeal(*i)); err != nil || !ok {
		return false, err
	}
	items, err := j.s.Store.ListIssueItems(j.org, i.ID)
	if err != nil || len(items) > 0 {
		return false, err
	}
	list, err := j.decisionsOf(i.ID)
	if err != nil {
		return false, err
	}
	for _, d := range list {
		if ok, err := j.mine(originDecision, d.ID, decisionSeal(d)); err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

func (j *originJudge) linkedDecision(id string) (bool, error) {
	d, err := found(j.s.Store.GetDecision(j.org, id))
	if err != nil || d == nil {
		return false, err
	}
	if ok, err := j.mine(originDecision, d.ID, decisionSeal(*d)); err != nil || !ok {
		return false, err
	}
	ids, err := j.issueRefs(*d)
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		if ok, err := j.linkedIssue(id); err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

func (j *originJudge) linkedIncident(id string, depth int) (bool, error) {
	i, err := found(j.s.Store.GetIncident(j.org, id))
	if err != nil || i == nil {
		return false, err
	}
	if ok, err := j.mine(originIncident, i.ID, incidentSeal(*i)); err != nil || !ok {
		return false, err
	}
	return j.links(i.FollowUps, depth+1)
}

package service

// runners.go omixor-runner(使用者自己電腦上的角色自動執行)回報的狀態與執行紀錄,以及網頁下給它的指令。
//
// 回報(SyncRunner):登入 runner 的組織成員,用自己的 token;不收角色身分與瀏覽器 session。runner id 認第一個回報的人,別人不能接手。
// 送來的內容當作不可信:任務要存在而且回報的人看得到;角色、任務標題由 server 決定;文字一律去控制字元、遮蔽機密、限長。
//
// 可見性:
//   - 清單與紀錄摘要:和任務一樣(連到看不到的專案的 Issue 的任務,它的紀錄不列、runner 上不顯示正在跑它)
//   - 日誌項目與錯誤訊息:只給 runner 的擁有者與組織管理員。日誌摘錄了角色實際讀到的內容(它的 docAccess、那台電腦的檔案),
//     可能超出「看得到任務」的範圍;任務已經不在的紀錄也只有這兩種人看得到
//
// 日誌上傳:那台電腦可以在本機關掉(omixor-runner config logs off;網頁改不了)。關掉時 runner 只送摘要;
// server 收到標了關閉的回報也不存任何日誌文字(model.RunnerRun.WithoutLogText)。之前已經收到的紀錄不會刪
//
// 等擁有者開始(Held):runner 本機決定哪些任務不自動執行(task_origin.go、runner/README.md),這裡只轉給畫面。
// 擁有者用 start 指令(下面)或在那台電腦執行 omixor-runner start 才會跑
//
// 角色設定(runner_settings.go):runner 回報,擁有者與組織管理員看得到,只有擁有者能改其中四個欄位。
//
// 指令(CommandRunner):只收瀏覽器登入(Principal.Browser);只有動作、任務編號與確認過的內容雜湊,不能改那台電腦的任何設定。
// 開始(start)要附上 PreviewTask 給的 digest,server 收指令時比對一次,runner 領取後再比對一次。
// 暫停、停止:runner 的擁有者或組織管理員。會讓電腦開始執行的指令(resume、start):只有擁有者(組織管理員也不行:
// 那是別人的電腦),而且那台要在本機打開允許遠端啟動(runner 收到後自己再檢查);
// 指令一分鐘內沒被取走就作廢,runner 離線時不收,免得很久以後才突然執行。

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"omixor-core/model"
	"omixor-core/redact"
	"omixor-core/store"
)

const (
	runnerOnlineWithin = time.Minute // 這段時間內回報過算在線
	runnerCommandTTL   = time.Minute // 指令沒被取走的有效時間
	maxRunnersPerOwner = 10          // 超過刪掉最久沒回報的
	runnerKeepRuns     = 50          // 每台保留最近幾筆紀錄
	runnerListRuns     = 200         // 清單最多回幾筆
	maxRunnerHeld      = 100         // 一台最多記幾個等擁有者開始的任務

	// RunnerOwnedCode 回報的 runner id 已經是別人的(runner 靠它換一個新的 id)
	RunnerOwnedCode = "runnerOwnedByOther"

	// MaxRunsPerSync 一次回報最多幾筆執行紀錄
	MaxRunsPerSync = 5
	// MaxRunnerEntries、MaxRunnerLogBytes 一筆紀錄保留的日誌尾段上限
	MaxRunnerEntries  = 200
	MaxRunnerLogBytes = 64 << 10
)

var (
	runnerIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
	// runId 是 runner 取的(任務編號-毫秒,例如 T-1-1700000000000)
	runnerRunIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// RunnerSyncInput runner 定期回報的內容
type RunnerSyncInput struct {
	Name          string            `json:"name"`
	RemoteControl bool              `json:"remoteControl"`
	Paused        bool              `json:"paused"`
	LogsOff       bool              `json:"logsOff,omitempty"` // 那台電腦關閉了日誌上傳
	TaskID        string            `json:"taskId,omitempty"`  // 進行中的任務(空 = 閒置)
	Runs          []model.RunnerRun `json:"runs,omitempty"`    // 新結束或進行中的執行紀錄(同 runId 取代)
	// Settings 角色設定(整份);nil = 這次沒有回報(舊版 runner 或讀不到設定檔)
	Settings       *[]model.RunnerAgentSetting `json:"settings,omitempty"`
	SettingResults []model.RunnerSettingResult `json:"settingResults,omitempty"`
	// Held 開了自動執行、但要等擁有者開始的任務(整份取代)
	Held []model.RunnerHeldTask `json:"held,omitempty"`
}

// RunnerSyncResult 回給 runner 的內容
type RunnerSyncResult struct {
	Command *model.RunnerCommand `json:"command,omitempty"`
	// Changes 等這台套用的設定修改(回報結果之前每次都給;runner 用 ID 認重複)
	Changes []model.RunnerSettingChange `json:"changes,omitempty"`
}

// RunnerView 網頁上的一台 runner
type RunnerView struct {
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	Owner          *model.ActorView `json:"owner,omitempty"`
	Online         bool             `json:"online"`
	RemoteControl  bool             `json:"remoteControl"`
	Paused         bool             `json:"paused"`
	LogsOff        bool             `json:"logsOff"`
	TaskID         string           `json:"taskId,omitempty"`
	LastSeen       model.Time       `json:"lastSeen"`
	PendingCommand string           `json:"pendingCommand,omitempty"`
	// PendingTaskID 等著被取走的指令針對的任務(和 PendingCommand 同樣的人才有,而且要看得到那個任務)
	PendingTaskID string `json:"pendingTaskId,omitempty"`
	// Held 這台不會自動執行、等擁有者開始的任務(只列呼叫者看得到、還在待領取的)
	Held []model.RunnerHeldTask `json:"held,omitempty"`
	// CanControl 呼叫者是擁有者或組織管理員、IsOwner 是擁有者(恢復、啟動只有擁有者)。
	// 只決定畫面顯不顯示按鈕,真正的檢查在 CommandRunner
	CanControl bool `json:"canControl"`
	IsOwner    bool `json:"isOwner"`
}

// runnerCaller 呼叫者(人)在組織裡的身分:actor id、是不是組織管理員、專案可見範圍
type runnerCaller struct {
	actor string
	admin bool
	acc   *projectAccess
}

func (c runnerCaller) owns(r model.RunnerRecord) bool { return c.actor != "" && r.Owner == c.actor }
func (c runnerCaller) controls(r model.RunnerRecord) bool {
	return c.admin || c.owns(r)
}

// checkCommand 這個呼叫者能不能對這台下這個指令:會讓那台開始執行的只有擁有者,其他的擁有者或組織管理員
func (c runnerCaller) checkCommand(r model.RunnerRecord, action string) error {
	switch {
	case !c.controls(r):
		return fail(403, "只有這台 runner 的擁有者或組織管理員可以控制它")
	case model.RunnerStartsWork(action) && !c.owns(r):
		return fail(403, "只有這台 runner 的擁有者可以恢復或啟動它;組織管理員只能暫停、停止")
	}
	return nil
}

func (s *Service) runnerCaller(p *model.Principal, org string) (runnerCaller, error) {
	var c runnerCaller
	if err := notAgent(p); err != nil {
		return c, err
	}
	role, err := s.orgRole(p, org)
	if err != nil {
		return c, err
	}
	c.admin = role == "admin"
	if c.actor, err = s.callerActorID(p, org); err != nil {
		return c, err
	}
	c.acc, err = s.newProjectAccess(p, org)
	return c, err
}

// visibleTasks 組織的任務:all 全部、visible 呼叫者看得到的(都以 id 為鍵)
func (s *Service) visibleTasks(c runnerCaller, org string) (all, visible map[string]model.AgentTask, err error) {
	list, err := s.Store.ListAgentTasks(org)
	if err != nil {
		return nil, nil, err
	}
	all, visible = map[string]model.AgentTask{}, map[string]model.AgentTask{}
	for _, t := range list {
		all[t.ID] = t
	}
	seen, err := c.acc.FilterTasks(list)
	if err != nil {
		return nil, nil, err
	}
	for _, t := range seen {
		visible[t.ID] = t
	}
	return all, visible, nil
}

// SyncRunner runner 回報狀態與紀錄,取回待執行的指令
func (s *Service) SyncRunner(p *model.Principal, org, id string, in RunnerSyncInput) (*RunnerSyncResult, error) {
	c, err := s.runnerCaller(p, org)
	if err != nil {
		return nil, err
	}
	if p.Browser {
		return nil, fail(403, "runner 回報要用 omixor-runner 登入的 token,不收網頁登入")
	}
	if !runnerIDRe.MatchString(id) {
		return nil, fail(400, "runner id 不合法")
	}
	_, visible, err := s.visibleTasks(c, org)
	if err != nil {
		return nil, err
	}
	now := s.now()
	rec := model.RunnerRecord{Org: org, ID: id, Owner: c.actor, Name: runnerText(in.Name, 80),
		RemoteControl: in.RemoteControl, Paused: in.Paused, LogsOff: in.LogsOff, LastSeen: model.Time{Time: now}, Settings: sanitizeRunnerSettings(in.Settings)}
	if t, ok := visible[strings.ToUpper(strings.TrimSpace(in.TaskID))]; ok {
		rec.TaskID = t.ID
	}
	rec.Held = heldTasks(in.Held, visible)
	if err := s.Store.SaveRunnerStatus(rec); errors.Is(err, store.ErrRunnerOwner) {
		return nil, &Error{Code: 403, Msg: "這個 runner id 是別人的", Data: map[string]any{"code": RunnerOwnedCode}}
	} else if err != nil {
		return nil, err
	}
	if err := s.pruneRunners(org, c.actor); err != nil {
		return nil, err
	}
	for i, run := range in.Runs {
		if i >= MaxRunsPerSync {
			break
		}
		t, ok := visible[strings.ToUpper(strings.TrimSpace(run.TaskID))]
		if !ok || !runnerRunIDRe.MatchString(run.RunID) {
			continue
		}
		if in.LogsOff || run.LogsOff {
			run = run.WithoutLogText()
		}
		if err := s.Store.SaveRunnerRun(org, id, sanitizeRunnerRun(run, t, now), runnerKeepRuns); err != nil {
			return nil, err
		}
	}
	cmd, err := s.Store.TakeRunnerCommand(org, id, now.Add(-runnerCommandTTL))
	if err != nil {
		return nil, err
	}
	if cmd != nil && model.RunnerStartsWork(cmd.Action) && !in.RemoteControl { // 下指令之後本機關掉了允許遠端啟動
		cmd = nil
	}
	changes, err := s.settleRunnerSettings(org, id, in, now)
	if err != nil {
		return nil, err
	}
	return &RunnerSyncResult{Command: cmd, Changes: changes}, nil
}

// heldTasks 只留看得到、還在待領取的任務與認得的原因(回報與讀取都過:內容是 runner 給的,可見範圍依讀的人)
func heldTasks(in []model.RunnerHeldTask, visible map[string]model.AgentTask) []model.RunnerHeldTask {
	var out []model.RunnerHeldTask
	seen := map[string]bool{}
	for _, h := range in {
		t, ok := visible[strings.ToUpper(strings.TrimSpace(h.TaskID))]
		if !ok || seen[t.ID] || t.Status != "queued" || !slices.Contains(model.HoldReasons, h.Reason) || len(out) >= maxRunnerHeld {
			continue
		}
		seen[t.ID] = true
		out = append(out, model.RunnerHeldTask{TaskID: t.ID, Reason: h.Reason})
	}
	return out
}

func (s *Service) pruneRunners(org, owner string) error {
	list, err := s.Store.ListRunners(org) // 最近回報的在前
	if err != nil {
		return err
	}
	n := 0
	for _, r := range list {
		if r.Owner != owner {
			continue
		}
		if n++; n > maxRunnersPerOwner {
			if err := s.Store.DeleteRunner(org, r.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// runnerText runner 送來的文字:去控制字元、遮機密、限長
func runnerText(v string, max int) string {
	return redact.Cap(redact.Secrets(redact.StripControl(v, false)), max)
}

// sanitizeRunnerRun 只收認得的欄位;角色、任務以 server 的資料為準,標題與角色名稱不存(讀的時候現查);日誌只留尾段
func sanitizeRunnerRun(in model.RunnerRun, t model.AgentTask, now time.Time) model.RunnerRun {
	out := model.RunnerRun{
		RunID: in.RunID, TaskID: t.ID, AgentID: t.AgentID, StartedAt: in.StartedAt, FinishedAt: in.FinishedAt,
		Outcome: runnerText(in.Outcome, 40), ReportedBy: runnerText(in.ReportedBy, 20), Error: runnerText(in.Error, 500),
		Model: runnerText(in.Model, 80), MCPStatus: runnerText(in.MCPStatus, 200),
		DurationSeconds: max(in.DurationSeconds, 0), CostUSD: max(in.CostUSD, 0), ToolCalls: max(in.ToolCalls, 0), ServerCalls: max(in.ServerCalls, 0),
		Truncated: in.Truncated, LogsOff: in.LogsOff,
	}
	if out.StartedAt.IsZero() || out.StartedAt.After(now.Add(time.Hour)) {
		out.StartedAt = model.Time{Time: now}
	}
	size := 0
	for i := len(in.Entries) - 1; i >= 0; i-- { // 從最新的往回收,超過上限就丟掉較舊的
		e := in.Entries[i]
		e = model.RunnerLogEntry{At: e.At, Kind: runnerText(e.Kind, 20), Status: runnerText(e.Status, 20), Tool: runnerText(e.Tool, 120),
			Args: runnerText(e.Args, 200), Text: runnerText(e.Text, 300)}
		size += len(e.Kind) + len(e.Status) + len(e.Tool) + len(e.Args) + len(e.Text) + 40
		if len(out.Entries) >= MaxRunnerEntries || size > MaxRunnerLogBytes {
			out.Truncated = true
			break
		}
		out.Entries = append(out.Entries, e)
	}
	slices.Reverse(out.Entries)
	out.EntryCount = len(out.Entries)
	return out
}

// ListRunners 組織的 runner(組織成員)
func (s *Service) ListRunners(p *model.Principal, org string) ([]RunnerView, error) {
	c, err := s.runnerCaller(p, org)
	if err != nil {
		return nil, err
	}
	list, err := s.Store.ListRunners(org)
	if err != nil {
		return nil, err
	}
	_, visible, err := s.visibleTasks(c, org)
	if err != nil {
		return nil, err
	}
	owners := make([]string, 0, len(list))
	for _, r := range list {
		owners = append(owners, r.Owner)
	}
	names, err := s.LoadActors(owners...)
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := []RunnerView{}
	for _, r := range list {
		v := RunnerView{ID: r.ID, Name: r.Name, Owner: names.View(r.Owner), Online: runnerOnline(r, now), RemoteControl: r.RemoteControl,
			Paused: r.Paused, LogsOff: r.LogsOff, LastSeen: r.LastSeen, CanControl: c.controls(r), IsOwner: c.owns(r)}
		if _, ok := visible[r.TaskID]; ok {
			v.TaskID = r.TaskID
		}
		v.Held = heldTasks(r.Held, visible)
		// 等著被取走的指令只給能控制這台的人看
		if c.controls(r) && r.Command.Action != "" && r.CommandAt.After(now.Add(-runnerCommandTTL)) {
			v.PendingCommand = r.Command.Action
			if _, ok := visible[r.Command.TaskID]; ok {
				v.PendingTaskID = r.Command.TaskID
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func runnerOnline(r model.RunnerRecord, now time.Time) bool {
	return now.Sub(r.LastSeen.Time) < runnerOnlineWithin
}

// ListRunnerRuns 執行紀錄摘要(新的在前;組織成員,看得到任務的才列);taskID 非空只列那個任務的
func (s *Service) ListRunnerRuns(p *model.Principal, org, taskID string) ([]model.RunnerRun, error) {
	c, err := s.runnerCaller(p, org)
	if err != nil {
		return nil, err
	}
	list, err := s.Store.ListRunnerRuns(org, strings.ToUpper(strings.TrimSpace(taskID)), runnerListRuns)
	if err != nil {
		return nil, err
	}
	return s.presentRunnerRuns(c, org, list)
}

// GetRunnerRun 一筆紀錄;看不到的和不存在一樣 404。日誌項目只給擁有者與組織管理員
func (s *Service) GetRunnerRun(p *model.Principal, org, runnerID, runID string) (*model.RunnerRun, error) {
	c, err := s.runnerCaller(p, org)
	if err != nil {
		return nil, err
	}
	notFound := fail(404, "找不到這筆執行紀錄")
	run, err := s.Store.GetRunnerRun(org, runnerID, runID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFound
	} else if err != nil {
		return nil, err
	}
	out, err := s.presentRunnerRuns(c, org, []model.RunnerRun{*run})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, notFound
	}
	return &out[0], nil
}

// presentRunnerRuns 套可見性規則(檔頭),補角色、任務標題、runner 與擁有者
func (s *Service) presentRunnerRuns(c runnerCaller, org string, list []model.RunnerRun) ([]model.RunnerRun, error) {
	all, visible, err := s.visibleTasks(c, org)
	if err != nil {
		return nil, err
	}
	runners, err := s.Store.ListRunners(org)
	if err != nil {
		return nil, err
	}
	byID, owners := map[string]model.RunnerRecord{}, []string{}
	for _, r := range runners {
		byID[r.ID] = r
		owners = append(owners, r.Owner)
	}
	names, err := s.LoadActors(owners...)
	if err != nil {
		return nil, err
	}
	agents, err := s.Store.ListAgents(org)
	if err != nil {
		return nil, err
	}
	agentNames := map[string]string{}
	for _, g := range agents {
		agentNames[g.ID] = g.Name
	}
	out := []model.RunnerRun{}
	for _, run := range list {
		r := byID[run.RunnerID]
		detail := c.controls(r)
		t, ok := visible[run.TaskID]
		if !ok {
			if _, exists := all[run.TaskID]; exists || !detail {
				continue
			}
		}
		run.Title, run.AgentName = t.Title, agentNames[run.AgentID]
		run.RunnerName, run.Owner = r.Name, names.View(r.Owner)
		if !detail {
			run.Error, run.Entries, run.DetailHidden = "", nil, true
		}
		out = append(out, run)
	}
	return out, nil
}

// CommandRunner 網頁對一台 runner 下指令(規則見檔頭)
func (s *Service) CommandRunner(p *model.Principal, org, runnerID string, cmd model.RunnerCommand) error {
	c, err := s.runnerCaller(p, org)
	if err != nil {
		return err
	}
	if !p.Browser {
		return fail(403, "遠端控制 runner 只能在網頁上操作")
	}
	r, err := s.Store.GetRunner(org, runnerID)
	if errors.Is(err, store.ErrNotFound) {
		return fail(404, "找不到這台 runner")
	} else if err != nil {
		return err
	}
	if err := c.checkCommand(*r, cmd.Action); err != nil {
		return err
	}
	now := s.now()
	if !runnerOnline(*r, now) {
		return fail(409, "這台 runner 目前離線")
	}
	if model.RunnerStartsWork(cmd.Action) && !r.RemoteControl {
		return fail(409, "這台電腦沒有打開允許遠端啟動(要在那台電腦執行 omixor-runner config remote on)")
	}
	taskID := strings.ToUpper(strings.TrimSpace(cmd.TaskID))
	digest := ""
	switch cmd.Action {
	case model.RunnerPause, model.RunnerResume:
		taskID = ""
	case model.RunnerStop:
		if r.TaskID == "" || (taskID != "" && taskID != r.TaskID) {
			return fail(409, "這台 runner 沒有在執行這個任務")
		}
		taskID = r.TaskID
	case model.RunnerStart:
		if r.TaskID != "" {
			return fail(409, "這台 runner 正在執行任務,請等它做完或先停止")
		}
		_, visible, err := s.visibleTasks(c, org)
		if err != nil {
			return err
		}
		t, ok := visible[taskID]
		if !ok {
			return fail(404, "找不到任務 %s", cmd.TaskID)
		}
		if t.Status != "queued" {
			return fail(409, "%s 不是待領取,不能啟動", t.ID)
		}
		if err := s.checkStartDigest(p, org, t.ID, cmd.Digest); err != nil {
			return err
		}
		digest = cmd.Digest
	default:
		return fail(400, "action 必須是 pause、resume、stop、start 之一")
	}
	err = s.Store.SetRunnerCommand(org, r.ID, model.RunnerCommand{Action: cmd.Action, TaskID: taskID, Digest: digest}, now, now.Add(-runnerCommandTTL))
	if errors.Is(err, store.ErrRunnerBusy) {
		return fail(409, "上一個指令還沒被 runner 取走,請稍等")
	} else if err != nil {
		return err
	}
	s.Audit(p, "runner.command", org, map[string]any{"runner": r.ID, "action": cmd.Action, "task": taskID})
	return nil
}

// checkStartDigest 網頁的開始要綁定剛看過的內容(PreviewTask 的 digest);之後任務、相關內容或角色定義改過就不收
func (s *Service) checkStartDigest(p *model.Principal, org, taskID, digest string) error {
	if digest == "" {
		return fail(400, "要附上確認過的內容版本(digest);請重新整理網頁後再開始")
	}
	cur, err := s.PreviewTask(p, org, taskID)
	if err != nil {
		return err
	}
	if cur.Digest == "" {
		return fail(409, "%s 相關的內容太多,沒辦法整份確認,不能從網頁開始", taskID)
	}
	if cur.Digest != digest {
		return fail(409, "%s 的內容、相關內容或角色定義在你確認之後改過,請重新看一次", taskID)
	}
	return nil
}

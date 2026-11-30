package runner

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// Wake 讓迴圈提早檢查
func (r *Runner) Wake() {
	select {
	case r.st.wake <- struct{}{}:
	default:
	}
}

// Run 迴圈:每 Deps.Interval 檢查一次;Host.Subscribe 通知有變動時提早;ctx 結束就返回(進行中的那筆用 ctx 一起取消)。
// 由宿主明確啟動(通常 go r.Run(ctx));同一個 Runner 不要同時跑兩個迴圈
func (r *Runner) Run(ctx context.Context) {
	st := &r.st
	st.mu.Lock()
	st.loop = true
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		st.loop = false
		st.mu.Unlock()
		r.host.Changed()
	}()
	ch, unsub := r.host.Subscribe()
	if unsub != nil {
		defer unsub()
	}
	tick := time.NewTicker(r.deps.Interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-st.wake:
		case <-ch: // ch 是 nil 時永遠不會選到
		}
		for ctx.Err() == nil {
			org := r.host.CurrentOrg()
			if org == "" || !r.Tick(ctx, org) {
				break
			}
		}
		// 跑的期間累積的變動通知不用一則一則處理
		for drained := false; !drained; {
			select {
			case <-ch:
			default:
				drained = true
			}
		}
	}
}

// Tick 挑一筆可以跑的待領取任務來跑;有跑回 true(呼叫端會馬上再挑下一筆)。可以跑的是:
// 擁有者用 omixor-runner start 同意過的,或開了自動執行而且過得了 gate.go 的(過不了的不領取,留給擁有者)。
// 系統設定關掉「自動執行」時不領新任務(角色各自的 AutoRun 照舊保留;進行中的那筆照常做完,做完後下一輪就停)
func (r *Runner) Tick(ctx context.Context, org string) bool {
	if !r.host.FeatureEnabled(org) {
		return false
	}
	st := &r.st
	cfg, err := r.LoadConfig(org)
	if err != nil {
		st.setError("讀不到自動執行設定:" + err.Error())
		return false
	}
	auto := false
	if !r.Paused() { // 暫停只停自動領取;擁有者明確開始的照跑
		for _, c := range cfg.Agents {
			auto = auto || c.AutoRun
		}
	}
	approvals := r.startApprovals(org)
	if !auto && len(approvals.Tasks) == 0 {
		return false
	}
	// 一次一筆:人工啟動的那筆還在跑時,迴圈不另外領取(那筆結束後迴圈會被喚醒)
	if !st.acquire() {
		return false
	}
	defer st.release()
	cands := r.candidates(org, cfg, approvals, auto)
	if len(cands) == 0 {
		return false
	}
	bin := r.deps.Find()
	if bin == "" {
		// 不領取:任務留在待領取,裝好 claude 或別的執行者都還能處理
		st.setError(noClaudeError)
		r.host.Changed()
		return false
	}
	if msg := notLoggedInBlock(r.ensureLoggedIn(ctx, bin)); msg != "" {
		// 不領取、任務留在待領取;同一則訊息只記一次,不洗版
		st.mu.Lock()
		same := st.lastError == msg
		st.lastError = msg
		st.mu.Unlock()
		if !same {
			r.host.Changed()
		}
		return false
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i].task, cands[j].task
		if pi, pj := priorityRank(a.Priority), priorityRank(b.Priority); pi != pj {
			return pi < pj
		}
		return a.CreatedAt.Before(b.CreatedAt.Time)
	})
	for _, cand := range cands {
		t := cand.task
		c, ok := cfg.Agents[t.AgentID]
		if !ok {
			c = Config{TimeoutMinutes: defaultTimeout}
		}
		ran, err := r.runTask(ctx, org, t, c, bin, nil, cand.verify)
		if err != nil {
			st.mu.Lock()
			st.skip[org+"/"+t.ID] = r.deps.Now().Add(claimRetryAfter)
			st.lastError = err.Error()
			st.mu.Unlock()
			r.host.Changed()
			continue
		}
		if ran {
			return true
		}
	}
	return false
}

// candidate 一個可以領的任務;verify 拿領取回應的任務與角色再核一次(列出之後到領取之間可能被改過),回原因 = 不能執行
type candidate struct {
	task   model.AgentTask
	verify func(model.AgentTask, model.Agent) string
}

func (r *Runner) candidates(org string, cfg ConfigFile, approvals startApprovals, auto bool) []candidate {
	agents := r.agentsByID(org)
	now := r.deps.Now()
	queued := r.host.QueuedTasks(org)
	st := &r.st
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []candidate
	for _, t := range queued {
		g, c := agents[t.AgentID], cfg.Agents[t.AgentID]
		if t.Status != "queued" || !g.Active {
			continue
		}
		if until, ok := st.skip[org+"/"+t.ID]; ok && now.Before(until) {
			continue
		}
		switch {
		case approvals.covers(t, g, now):
			out = append(out, candidate{t, func(t model.AgentTask, g model.Agent) string {
				if !approvals.covers(t, g, now) {
					return "同意開始之後任務或角色定義改過"
				}
				return ""
			}})
		case auto && c.AutoRun && holdReason(c, g, t) == "":
			out = append(out, candidate{t, func(t model.AgentTask, g model.Agent) string { return HoldText(holdReason(c, g, t)) }})
		}
	}
	return out
}

func priorityRank(p string) int {
	for i, v := range model.IssuePriorities {
		if v == p {
			return i
		}
	}
	return len(model.IssuePriorities)
}

func (r *Runner) findAgent(org, id string) *model.Agent {
	for _, g := range r.host.Agents(org) {
		if strings.EqualFold(g.ID, id) {
			g := g.Clone()
			return &g
		}
	}
	return nil
}

// StartTask 人工啟動一筆待領取的任務(「自動執行」關著的角色用):用角色存好的設定(沒存過 = 預設設定,
// 只用 omixor 工具),即使角色的 autoRun 是關的也跑,領取、執行、回報都走 runTask。by 是啟動的人(宿主的型別,原樣交給 Host.Claim;可為 nil)。
// 先檢查:系統設定的「自動執行」開著、角色啟用、任務還是待領取、找得到 claude、已登入。
// 一次一筆:迴圈或另一筆人工啟動的正在跑時直接回錯誤(不排隊),請使用者等它做完或先停止。
// 通過檢查就在背景執行並回傳一個執行結束時關閉的 channel;領取失敗(被別人領走等)記在 lastError,不回給呼叫端。
// 回傳的錯誤都是 UserError
func (r *Runner) StartTask(ctx context.Context, org, taskID string, by any) (<-chan struct{}, error) {
	return r.StartConfirmed(ctx, org, taskID, "", by)
}

// StartConfirmed 同 StartTask,confirmed 是啟動的人看過的版本(model.StartDigest):領到的內容或角色定義不是那一份就放掉。
// 沒給的話,能碰檔案的角色只啟動過得了 gate.go 的任務
func (r *Runner) StartConfirmed(ctx context.Context, org, taskID, confirmed string, by any) (<-chan struct{}, error) {
	if org == "" {
		return nil, UserError{"還沒有組織"}
	}
	if !r.host.FeatureEnabled(org) {
		return nil, UserError{"「自動執行」在系統設定裡關閉了,不能啟動任務"}
	}
	task, err := r.host.GetTask(org, taskID)
	if err != nil || task == nil {
		return nil, UserError{"找不到任務 " + taskID}
	}
	if task.Status != "queued" {
		return nil, UserError{"任務 " + taskID + " 不是待領取,不能啟動"}
	}
	if g := r.findAgent(org, task.AgentID); g == nil || !g.Active {
		return nil, UserError{"角色 " + task.AgentID + " 已停用,不能啟動它的任務"}
	}
	bin := r.deps.Find()
	if bin == "" {
		return nil, UserError{noClaudeError}
	}
	if msg := notLoggedInBlock(r.ensureLoggedIn(ctx, bin)); msg != "" {
		return nil, UserError{msg}
	}
	cfg, err := r.LoadConfig(org)
	if err != nil {
		return nil, UserError{"讀不到自動執行設定:" + err.Error()}
	}
	c, ok := cfg.Agents[task.AgentID]
	if !ok {
		c = Config{TimeoutMinutes: defaultTimeout}
	}
	st := &r.st
	if !st.acquire() {
		return nil, UserError{"目前已有任務在自動執行,請等它做完(或先停止)再啟動"}
	}
	done := make(chan struct{})
	st.manual.Add(1)
	go func() {
		defer st.manual.Done()
		defer close(done)
		defer st.release()
		ran, err := r.runTask(ctx, org, *task, c, bin, by, confirmedVerify(c, confirmed))
		switch {
		case err != nil:
			st.setError(err.Error())
			r.host.Changed()
		case !ran:
			st.setError(task.ID + " 沒有啟動:已被別人領取")
			r.host.Changed()
		}
		r.Wake() // 做完後迴圈接著看自動執行的角色
	}()
	return done, nil
}

// confirmedVerify 明確啟動領到之後的核對;nil = 不用核對
func confirmedVerify(c Config, confirmed string) func(model.AgentTask, model.Agent) string {
	switch {
	case confirmed != "":
		return func(t model.AgentTask, g model.Agent) string {
			if t.Origin == nil || model.StartDigest(t.Origin.Digest, RoleDigest(g)) != confirmed {
				return "確認開始之後任務、相關內容或角色定義改過,請重新看過再開始"
			}
			return ""
		}
	case c.elevated():
		return func(t model.AgentTask, g model.Agent) string {
			if why := holdReason(c, g, t); why != "" {
				return HoldText(why) + "(啟動沒有附上確認過的版本)"
			}
			return ""
		}
	}
	return nil
}

// StopTask 停掉目前在跑的那筆(任務回報 blocked「人工停止」);沒有在跑回 false
func (r *Runner) StopTask() bool {
	st := &r.st
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.current == nil || st.cancel == nil {
		return false
	}
	st.stopped = true
	st.cancel()
	return true
}

// runTask 領取並執行一筆。被別人領走(409)回 false、nil;領取時其他錯誤回 error(之後一段時間不再試);
// 領到之後的任何失敗都回報 blocked,不回 error。verify 不是 nil(沒有人明確啟動、或同意的是特定內容)時,
// 領到之後用領取回應再核一次,不過就放掉、回 error
func (r *Runner) runTask(ctx context.Context, org string, t model.AgentTask, c Config, bin string, by any, verify func(model.AgentTask, model.Agent) string) (bool, error) {
	logf := r.deps.Logf
	// 人工啟動:領取以啟動的人署名(核心的領取者);執行中的回報照舊是系統的工作
	res, err := r.host.Claim(org, service.ClaimInput{AgentID: t.AgentID, TaskID: t.ID, Origin: true, OwnerOnly: c.elevated()}, by)
	if err != nil {
		if service.Code(err) == 409 {
			logf("%s 已被別人領取,跳過", t.ID)
			return false, nil
		}
		logf("領取 %s 失敗:%v", t.ID, err)
		return false, fmt.Errorf("領取 %s 失敗:%v", t.ID, err)
	}
	if res == nil || res.Task == nil || res.Credential == nil {
		return false, nil
	}
	task := *res.Task
	g := model.Agent{ID: task.AgentID, Name: task.AgentID}
	if res.Agent != nil {
		g = *res.Agent
	}
	if verify != nil {
		var claimed model.Agent // 沒帶角色定義:零值,要核對定義的一律過不了
		if res.Agent != nil {
			claimed = *res.Agent
		}
		if why := verify(task, claimed); why != "" {
			if err := r.host.Release(org, task.ID, "領取後不能自動執行:"+why); err != nil {
				logf("%s 放掉領取失敗(租約到期後會退回):%v", task.ID, err)
			}
			return false, fmt.Errorf("%s 沒有執行:%s", task.ID, why)
		}
	}
	r.dropStartApproval(org, task.ID) // 一次性:領到了就用掉
	cred := *res.Credential
	secret := cred.Secret
	scrub := func(s string) string {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "***")
		}
		return s
	}

	st := &r.st
	started := r.deps.Now()
	startedAt := model.Time{Time: started.UTC().Truncate(time.Second)}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	st.mu.Lock()
	st.current = &Current{AgentID: g.ID, AgentName: g.Name, Org: org, StartedAt: startedAt, TaskID: task.ID, Title: task.Title}
	st.cancel, st.stopped = cancel, false
	st.mu.Unlock()
	r.host.Changed()
	logf("開始 %s「%s」(角色 %s)", task.ID, task.Title, g.ID)

	rec := Record{AgentID: g.ID, AgentName: g.Name, StartedAt: startedAt, TaskID: task.ID, Title: task.Title}
	runRec := newRecorder(org, g, task, started, secret)
	st.mu.Lock()
	st.rec = runRec
	st.mu.Unlock()
	result, costUSD, runErr := r.execClaude(runCtx, org, g, task, c, bin, cred, res.AutoPostsResult, runRec.onEvent, func(text string) {
		st.mu.Lock()
		if st.current != nil {
			st.current.LastOutput = tailRunes(scrub(text), outputMaxRunes)
		}
		st.mu.Unlock()
		r.host.Changed()
	})
	rec.CostUSD = costUSD

	st.mu.Lock()
	stopped := st.stopped || ctx.Err() != nil // 宿主程式結束(ctx 取消)也算停止,不當成失敗
	st.current, st.cancel, st.stopped, st.rec = nil, nil, false, nil
	st.mu.Unlock()

	// 回報:Claude 已經自己回報(不是進行中)就不重複
	rec.Outcome = "error"
	cur, gerr := r.host.GetTask(org, task.ID)
	switch {
	case gerr != nil:
		rec.Error = scrub("讀不到任務狀態:" + gerr.Error())
	case cur.Status != "inProgress":
		rec.ReportedBy = ReportedByRole
		rec.Outcome = cur.Status
		if cur.Status == "done" || cur.Status == "blocked" {
			r.host.RoleFinished(g, *cur)
		}
		if runErr != nil && cur.Status != "done" {
			rec.Error = truncRunes(scrub(runErr.Error()), errorMaxRunes)
		}
	default:
		rec.ReportedBy = ReportedByRunner
		var rep service.TaskReport
		status := "blocked"
		if stopped {
			note := "人工停止自動執行"
			rep, rec.Outcome, rec.Error = service.TaskReport{Status: &status, Note: &note}, "blocked", "人工停止"
		} else if runErr != nil {
			msg := truncRunes(scrub(runErr.Error()), errorMaxRunes)
			if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				msg = fmt.Sprintf("逾時(%d 分鐘)", c.TimeoutMinutes)
			}
			note := "自動執行失敗:" + msg
			rep, rec.Error = service.TaskReport{Status: &status, Note: &note}, msg
		} else if why := runRec.noWork(); why != "" {
			// 角色沒呼叫過任何 omixor 工具:不是「做完沒回報」,不能報 done
			note := why
			rep, rec.Error = service.TaskReport{Status: &status, Note: &note}, why
		} else {
			status = "done"
			text := truncRunes(scrub(strings.TrimSpace(result)), resultMaxRunes)
			if text == "" {
				text = "(自動執行完成,Claude 沒有留下文字結果)"
			}
			rep, rec.Outcome = service.TaskReport{Status: &status, Result: &text}, "done"
		}
		if err := r.reportForRole(org, task.ID, cred.Code, rep); err != nil {
			rec.Outcome = "error"
			rec.Error = scrub("回報失敗:" + err.Error())
		}
	}
	fin := r.deps.Now()
	rec.FinishedAt = model.Time{Time: fin.UTC().Truncate(time.Second)}
	rec.DurationSeconds = int(fin.Sub(started).Seconds())
	rec = r.finishRunLog(org, runRec, rec)
	rec.Org = org
	st.mu.Lock()
	st.history = append([]Record{rec}, st.history...)
	if len(st.history) > historyMax {
		st.history = st.history[:historyMax]
	}
	if rec.Outcome == "error" {
		st.lastError = task.ID + ":" + rec.Error
	} else {
		st.lastError = ""
	}
	st.mu.Unlock()
	r.host.Changed()
	logf("結束 %s:%s %s", task.ID, rec.Outcome, rec.Error)
	return true, nil
}

// Start 在背景啟動迴圈(同一個 Runner 重複呼叫沒有作用);預設不會自動啟動,要宿主明確呼叫。
// 迴圈到 ctx 結束或 Shutdown 為止;進行中的那筆跟著取消(任務回報 blocked)
func (r *Runner) Start(ctx context.Context) {
	r.loopMu.Lock()
	defer r.loopMu.Unlock()
	if r.loopCancel != nil {
		return
	}
	lctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	r.loopCancel, r.loopDone = cancel, done
	go func() {
		defer close(done)
		r.Run(lctx)
	}()
}

// Shutdown 停掉迴圈並等它結束(沒啟動過是空操作);之後可以再 Start。人工停止單筆用 StopTask
func (r *Runner) Shutdown() {
	r.loopMu.Lock()
	cancel, done := r.loopCancel, r.loopDone
	r.loopCancel, r.loopDone = nil, nil
	r.loopMu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
}

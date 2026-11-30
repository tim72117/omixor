package runner

// sync.go 把狀態與執行紀錄回報給 server(網頁的「執行日誌」),並處理網頁下的指令。
//
//	回報的內容:這台是否允許遠端啟動、暫停中沒有、進行中的任務、進行中與剛結束的執行紀錄(日誌尾段;已遮蔽機密,見 runlog.go),
//	            以及各角色的設定(remote_config.go;家目錄寫成 ~)
//	日誌上傳:本機可以關掉(config logs off;server 改不了),關掉時紀錄只送摘要(model.RunnerRun.WithoutLogText)。
//	            任務本身的回報(結果、備註)不受影響
//	指令:pause(不再自動領取)、stop(停掉指定的那筆)、resume、start。resume、start 會讓這台電腦開始執行,
//	      本機設定「允許遠端啟動」(預設關)開著才做;server 的檢查不算數,這裡收到後自己再查一次
//	指令只有動作、任務編號與確認過的內容雜湊。角色設定的遠端修改只限自動執行、模型、推論強度、逾時,而且要允許遠端啟動(remote_config.go);
//	指令路徑、工作資料夾、allowBash、權限、工具白名單只在本機改
//	宿主沒實作 Reporter、或 server 是舊版(沒有這個路由)就只在本機跑,行為和以前一樣

import (
	"context"
	"slices"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// Reporter 選用:宿主能把狀態與紀錄送上 server、收網頁的指令
type Reporter interface {
	// RemoteStartAllowed 本機設定「允許遠端啟動」(每次現讀;預設關)
	RemoteStartAllowed() bool
	// LogUploadAllowed 本機設定「上傳執行日誌」(每次現讀;預設開)
	LogUploadAllowed() bool
	Sync(org string, in service.RunnerSyncInput) (*service.RunnerSyncResult, error)
}

const (
	unsentMax           = 20               // 送不出去時最多留幾筆結束的紀錄
	syncRetryAfter      = time.Minute      // 回報失敗後多久再試
	syncUnsupportedWait = 10 * time.Minute // server 沒有這個功能(舊版)多久再看一次
)

type unsentRun struct {
	org string
	run model.RunnerRun
}

// upload 日誌 → 回報用的紀錄(日誌只送尾段)
func (l RunLog) upload() model.RunnerRun {
	entries := l.Entries
	truncated := l.Truncated
	if len(entries) > service.MaxRunnerEntries {
		entries, truncated = entries[len(entries)-service.MaxRunnerEntries:], true
	}
	return model.RunnerRun{
		RunID: l.RunID, TaskID: l.TaskID, StartedAt: l.StartedAt, FinishedAt: l.FinishedAt, Outcome: l.Outcome, ReportedBy: l.ReportedBy,
		Error: l.Error, Model: l.Model, MCPStatus: l.MCPStatus, DurationSeconds: l.DurationSeconds, CostUSD: l.CostUSD,
		ToolCalls: l.ToolCalls, ServerCalls: l.ServerCalls, Truncated: truncated, Entries: append([]model.RunnerLogEntry{}, entries...),
	}
}

// snapshot 進行中那筆目前的日誌
func (r *recorder) snapshot() model.RunnerRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.log.upload()
	run.Outcome = model.RunnerOutcomeRunning
	return run
}

// queueUpload 結束的紀錄排進下次回報(宿主不回報時不留)
func (r *Runner) queueUpload(org string, l RunLog) {
	rep, ok := r.host.(Reporter)
	if !ok {
		return
	}
	run := l.upload()
	if !rep.LogUploadAllowed() { // 關閉期間結束的紀錄,之後打開也不補送日誌
		run = run.WithoutLogText()
	}
	r.st.mu.Lock()
	defer r.st.mu.Unlock()
	r.st.unsent = append(r.st.unsent, unsentRun{org, run})
	if n := len(r.st.unsent) - unsentMax; n > 0 {
		r.st.unsent = r.st.unsent[n:]
	}
}

// stripLogs 每筆只留摘要(回新的 slice:送失敗時留著重送的那份不動)
func stripLogs(runs []model.RunnerRun) []model.RunnerRun {
	out := make([]model.RunnerRun, len(runs))
	for i, run := range runs {
		out[i] = run.WithoutLogText()
	}
	return out
}

// Paused 從網頁暫停中(不自動領取新任務)。只記在記憶體:在本機重新執行 run 就解除
func (r *Runner) Paused() bool {
	r.st.mu.Lock()
	defer r.st.mu.Unlock()
	return r.st.paused
}

func (r *Runner) setPaused(v bool) {
	r.st.mu.Lock()
	r.st.paused = v
	r.st.mu.Unlock()
	r.host.Changed()
}

// report 回報一次,回傳 server 交付的指令與設定修改;沒送出的紀錄與結果留到下次
func (r *Runner) report(org string) (*service.RunnerSyncResult, error) {
	rep, ok := r.host.(Reporter)
	if !ok || org == "" {
		return nil, nil
	}
	in := service.RunnerSyncInput{RemoteControl: rep.RemoteStartAllowed(), Settings: r.settingsReport(org)}
	st := &r.st
	st.mu.Lock()
	in.Paused = st.paused
	var rc *recorder
	if st.current != nil && st.current.Org == org {
		in.TaskID, rc = st.current.TaskID, st.rec
	}
	var keep []unsentRun
	for _, u := range st.unsent {
		if u.org == org && len(in.Runs) < service.MaxRunsPerSync-1 { // 留一格給進行中的
			in.Runs = append(in.Runs, u.run)
		} else {
			keep = append(keep, u)
		}
	}
	st.unsent = keep
	in.SettingResults = slices.Clone(st.results[org])
	st.mu.Unlock()
	finished := in.Runs[:len(in.Runs):len(in.Runs)] // 進行中的不算,失敗時不用留
	if held, err := r.Held(org); err == nil {
		for _, h := range held {
			in.Held = append(in.Held, model.RunnerHeldTask{TaskID: h.Task.ID, Reason: h.Reason})
		}
	}
	if rc != nil {
		in.Runs = append(finished, rc.snapshot())
	}
	if in.LogsOff = !rep.LogUploadAllowed(); in.LogsOff { // 送出前再看一次:排隊之後才關掉的也不送
		in.Runs = stripLogs(in.Runs)
	}
	res, err := rep.Sync(org, in)
	if err != nil {
		st.mu.Lock()
		var back []unsentRun
		for _, run := range finished {
			back = append(back, unsentRun{org, run})
		}
		st.unsent = append(back, st.unsent...)
		st.mu.Unlock()
		return nil, err
	}
	st.mu.Lock()
	if st.results != nil { // 送到的結果拿掉(results 只在回報的 goroutine 增加)
		st.results[org] = st.results[org][len(in.SettingResults):]
	}
	st.mu.Unlock()
	return res, nil
}

// SyncOnce 回報一次,套用收到的設定修改、執行收到的指令。ctx 是指令啟動的任務所用的 context
func (r *Runner) SyncOnce(ctx context.Context, org string) error {
	res, err := r.report(org)
	if err != nil || res == nil || ctx.Err() != nil {
		return err
	}
	r.applyChanges(org, res.Changes) // 先套設定,同一次的 start 用新的設定
	if res.Command != nil {
		r.apply(ctx, org, *res.Command)
	}
	return nil
}

// Flush 結束前把還沒送出的紀錄送出去;這時收到的指令與設定修改不處理
func (r *Runner) Flush(org string) error {
	_, err := r.report(org)
	return err
}

// apply 執行一則指令。會開始執行的指令一律先查本機的允許遠端啟動
func (r *Runner) apply(ctx context.Context, org string, cmd model.RunnerCommand) {
	rep, ok := r.host.(Reporter)
	if !ok {
		return
	}
	if model.RunnerStartsWork(cmd.Action) && !rep.RemoteStartAllowed() {
		r.deps.Logf("忽略網頁的指令 %s:這台沒有打開允許遠端啟動", cmd.Action)
		return
	}
	r.deps.Logf("網頁指令:%s %s", cmd.Action, cmd.TaskID)
	switch cmd.Action {
	case model.RunnerPause:
		r.setPaused(true)
	case model.RunnerResume:
		r.setPaused(false)
		r.Wake()
	case model.RunnerStop:
		r.st.mu.Lock()
		same := r.st.current != nil && r.st.current.Org == org && r.st.current.TaskID == cmd.TaskID
		r.st.mu.Unlock()
		if same { // 畫面上看到的那筆已經結束就不停別的
			r.StopTask()
		}
	case model.RunnerStart:
		if _, err := r.StartConfirmed(ctx, org, cmd.TaskID, cmd.Digest, nil); err != nil {
			r.st.setError(err.Error())
			r.host.Changed()
		}
	}
}

// RunSync 每 every 回報一次,直到 ctx 結束。server 沒有這個功能時安靜地退讓
func (r *Runner) RunSync(ctx context.Context, org string, every time.Duration) {
	if _, ok := r.host.(Reporter); !ok {
		return
	}
	last := ""
	for {
		wait := every
		if err := r.SyncOnce(ctx, org); err != nil {
			wait = syncRetryAfter
			msg := "回報狀態給 server 失敗:" + err.Error()
			if service.Code(err) == 404 {
				wait, msg = syncUnsupportedWait, "server 沒有接收這台的回報(server 版本太舊,或組織 "+org+" 已刪除、你已不是成員),網頁看不到這台的紀錄"
			}
			if msg != last {
				r.deps.Logf("%s", msg)
				last = msg
			}
		} else {
			last = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Wait 等人工(含網頁)啟動的那筆收尾
func (r *Runner) Wait() { r.st.manual.Wait() }

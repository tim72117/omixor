package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// reportingHost 只有回報用得到的部分;其他 Host 方法在這些測試裡不會被呼叫(呼叫到會 panic)
type reportingHost struct {
	Host
	allowed bool
	logsOff bool
	command *model.RunnerCommand
	err     error
	got     []service.RunnerSyncInput
}

func (h *reportingHost) RemoteStartAllowed() bool       { return h.allowed }
func (h *reportingHost) LogUploadAllowed() bool         { return !h.logsOff }
func (h *reportingHost) Changed()                       {}
func (h *reportingHost) Read(string, string, any) error { return fs.ErrNotExist }
func (h *reportingHost) FeatureEnabled(string) bool {
	return false // StartTask 到這裡就回錯誤:用 lastError 判斷有沒有嘗試啟動
}
func (h *reportingHost) Sync(_ string, in service.RunnerSyncInput) (*service.RunnerSyncResult, error) {
	h.got = append(h.got, in)
	if h.err != nil {
		return nil, h.err
	}
	return &service.RunnerSyncResult{Command: h.command}, nil
}

func newSyncRunner(h *reportingHost) *Runner {
	return New(h, Deps{Logf: func(string, ...any) {}})
}

func TestRemoteStartNeedsLocalOptIn(t *testing.T) {
	for _, action := range []string{model.RunnerStart, model.RunnerResume} {
		h := &reportingHost{command: &model.RunnerCommand{Action: action, TaskID: "T-1"}}
		r := newSyncRunner(h)
		r.setPaused(true)
		if err := r.SyncOnce(context.Background(), "o1"); err != nil {
			t.Fatal(err)
		}
		if !r.Paused() || r.st.lastError != "" {
			t.Fatalf("本機沒允許,%s 不能生效:paused=%v err=%q", action, r.Paused(), r.st.lastError)
		}
		h.allowed = true
		if err := r.SyncOnce(context.Background(), "o1"); err != nil {
			t.Fatal(err)
		}
		if action == model.RunnerResume && r.Paused() {
			t.Fatal("允許後 resume 要生效")
		}
		if action == model.RunnerStart && r.st.lastError == "" {
			t.Fatal("允許後 start 要嘗試啟動")
		}
	}
}

func TestRemotePauseAndStopWithoutOptIn(t *testing.T) {
	h := &reportingHost{command: &model.RunnerCommand{Action: model.RunnerPause}}
	r := newSyncRunner(h)
	if err := r.SyncOnce(context.Background(), "o1"); err != nil || !r.Paused() {
		t.Fatalf("pause 不需要允許遠端啟動:%v paused=%v", err, r.Paused())
	}
	canceled := false
	r.st.current, r.st.cancel = &Current{Org: "o1", TaskID: "T-2"}, func() { canceled = true }
	h.command = &model.RunnerCommand{Action: model.RunnerStop, TaskID: "T-1"}
	_ = r.SyncOnce(context.Background(), "o1")
	if canceled {
		t.Fatal("stop 指定的不是目前這筆就不停")
	}
	h.command = &model.RunnerCommand{Action: model.RunnerStop, TaskID: "T-2"}
	_ = r.SyncOnce(context.Background(), "o1")
	if !canceled {
		t.Fatal("stop 目前這筆要停")
	}
}

func TestSyncKeepsUnsentRunsOnFailure(t *testing.T) {
	h := &reportingHost{err: errors.New("offline")}
	r := newSyncRunner(h)
	entries := make([]RunLogEntry, service.MaxRunnerEntries+5)
	r.queueUpload("o1", RunLog{RunID: "T-1-1", TaskID: "T-1", Entries: entries, StartedAt: model.Time{Time: time.Now()}})
	if err := r.Flush("o1"); err == nil {
		t.Fatal("要回錯誤")
	}
	h.err = nil
	if err := r.Flush("o1"); err != nil {
		t.Fatal(err)
	}
	last := h.got[len(h.got)-1]
	if len(last.Runs) != 1 || len(last.Runs[0].Entries) != service.MaxRunnerEntries || !last.Runs[0].Truncated {
		t.Fatalf("失敗的紀錄要重送,日誌只送尾段:%d", len(last.Runs))
	}
	_ = r.Flush("o1")
	if got := h.got[len(h.got)-1]; len(got.Runs) != 0 {
		t.Fatal("送出成功的不重送")
	}
}

// 日誌上傳關閉:結束的、排隊中的、進行中的紀錄都不帶任何日誌文字
func TestLogsOffSendsNoLogText(t *testing.T) {
	const marker = "SECRETLINE"
	log := func(id string) RunLog {
		return RunLog{RunID: id, TaskID: "T-1", StartedAt: model.Time{Time: time.Now()}, Outcome: "error", Error: marker, MCPStatus: marker,
			Title: marker, AgentName: marker, SessionID: marker, ToolCalls: 3,
			Entries: []RunLogEntry{{Kind: LogText, Text: marker, Tool: marker, Args: marker, Status: marker}}}
	}
	check := func(t *testing.T, in service.RunnerSyncInput, runs int) {
		t.Helper()
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		if !in.LogsOff || len(in.Runs) != runs || strings.Contains(string(b), marker) {
			t.Fatalf("不能帶日誌文字:%s", b)
		}
		for _, run := range in.Runs {
			if !run.LogsOff || run.ToolCalls != 3 {
				t.Fatalf("摘要要留著:%+v", run)
			}
		}
	}

	h := &reportingHost{}
	r := newSyncRunner(h)
	r.queueUpload("o1", log("T-1-1")) // 打開時排隊,送出前關掉
	h.logsOff = true
	r.queueUpload("o1", log("T-1-2")) // 關閉時排隊
	r.st.current = &Current{Org: "o1", TaskID: "T-1"}
	r.st.rec = &recorder{log: log("T-1-3")} // 進行中
	if err := r.Flush("o1"); err != nil {
		t.Fatal(err)
	}
	check(t, h.got[0], 3)

	// 關閉期間排隊的,之後打開也不補送日誌
	h.err = errors.New("offline")
	r.st.current, r.st.rec = nil, nil
	r.queueUpload("o1", log("T-1-4"))
	_ = r.Flush("o1")
	h.err, h.logsOff = nil, false
	if err := r.Flush("o1"); err != nil {
		t.Fatal(err)
	}
	last := h.got[len(h.got)-1]
	if b, _ := json.Marshal(last); last.LogsOff || len(last.Runs) != 1 || strings.Contains(string(b), marker) {
		t.Fatalf("%s", b)
	}
}

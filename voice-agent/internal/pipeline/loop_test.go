package pipeline_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/client"

	"omixor-voice-agent/internal/host"
	"omixor-voice-agent/internal/host/hosttest"
	"omixor-voice-agent/internal/pipeline"
	"omixor-voice-agent/internal/pipeline/pipetest"
)

const jobID = "11111111-2222-3333-4444-555555555555"

func jobJSON(id, kind string, lease int) string {
	return fmt.Sprintf(`{"id":%q,"kind":%q,"script":%q,"options":{},"lease":%d}`, id, kind, pipetest.ScriptRel, lease)
}

type rig struct {
	fake *hosttest.Server
	ag   *pipeline.Agent
	sh   pipetest.Shuttle
	mu   sync.Mutex
	recs []pipeline.Record
	errs []string
}

func newRig(t *testing.T, mode string) *rig {
	t.Helper()
	sh := pipetest.NewShuttle(t)
	fake, srv := hosttest.New(t)
	cl := client.New(srv.URL)
	cl.Token = func() string { return "tok-123" }
	r := &rig{fake: fake, sh: sh}
	r.ag = &pipeline.Agent{
		Host: &host.Server{Client: cl, URL: srv.URL, Org: "o1"},
		Run:  executor(t, sh, mode),
		Name: "test-agent", Caps: []string{"batch", "collect"},
		Idle: 20 * time.Millisecond, Busy: 5 * time.Millisecond, Heartbeat: 50 * time.Millisecond, RetryWait: 5 * time.Millisecond,
		OnRecord: func(rec pipeline.Record) { r.mu.Lock(); r.recs = append(r.recs, rec); r.mu.Unlock() },
		OnError:  func(s string) { r.mu.Lock(); r.errs = append(r.errs, s); r.mu.Unlock() },
	}
	return r
}

func (r *rig) start(t *testing.T) (cancel func()) {
	ctx, c := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.ag.Loop(ctx) }()
	return func() {
		c()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Fatal("Loop 沒有結束")
		}
	}
}

func (r *rig) records() []pipeline.Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]pipeline.Record{}, r.recs...)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等不到:%s", what)
}

func TestLoopHappyCollect(t *testing.T) {
	for _, bare := range []bool{false, true} { // 回應有沒有包 {"result":…} 都要能收
		r := newRig(t, pipetest.ModeOK)
		r.fake.Bare = bare
		r.fake.Add(jobJSON(jobID, "collect", 600))
		stop := r.start(t)
		waitFor(t, "done 回報", func() bool { l := r.fake.Last(jobID); return l != nil && l.State == "done" })
		stop()
		r.assertAgent(t, jobID)
		last := r.fake.Last(jobID)
		if len(last.Result.Files) != 2 || last.Result.Files[0].SHA256 == "" || len(last.Result.Audio) == 0 {
			t.Fatalf("%+v", last)
		}
		if r.fake.Beat(jobID) < 1 {
			t.Fatal("開始前要先送一次 running")
		}
		body := r.fake.FirstNext()
		if body["agent"] != "test-agent" || fmt.Sprint(body["caps"]) != "[batch collect]" {
			t.Fatalf("%v", body)
		}
		if recs := r.records(); len(recs) != 1 || recs[0].Outcome != "done" || recs[0].Files != 2 {
			t.Fatalf("%+v", recs)
		}
		if !strings.Contains(r.fake.CallLog(), "POST /api/orgs/o1/integrations/voice/agent/jobs/"+jobID+"/report") {
			t.Fatal(r.fake.CallLog())
		}
	}
}

func TestLoopHeartbeatCadence(t *testing.T) {
	r := newRig(t, pipetest.ModeSlowOK) // 假 npm 睡 1 秒;心跳 50ms → 至少十來次
	r.fake.Add(jobJSON(jobID, "batch", 600))
	stop := r.start(t)
	waitFor(t, "done", func() bool { l := r.fake.Last(jobID); return l != nil && l.State == "done" })
	stop()
	if n := r.fake.Beat(jobID); n < 8 {
		t.Fatalf("1 秒內心跳 50ms 一次,只收到 %d 次", n)
	}
}

// 不指定心跳間隔時,間隔是租約的 1/3(至少 1 秒):lease=3 → 約 1 秒一次
func TestHeartbeatDefaultsToThirdOfLease(t *testing.T) {
	r := newRig(t, pipetest.ModeSleep)
	r.ag.Heartbeat = 0
	r.fake.Add(jobJSON(jobID, "batch", 3))
	stop := r.start(t)
	waitFor(t, "至少 3 次 running(開始 + 兩次心跳)", func() bool { return r.fake.Beat(jobID) >= 3 })
	stop()
}

func TestLeaseLostKillsSubprocessAndDrops(t *testing.T) {
	r := newRig(t, pipetest.ModeSleep)
	r.fake.Add(jobJSON(jobID, "batch", 600))
	stop := r.start(t)
	waitFor(t, "子行程已啟動", func() bool { _, err := os.Stat(r.sh.PID); return err == nil })
	r.fake.SetLost(jobID) // 下一次心跳回 409
	waitFor(t, "有紀錄", func() bool { return len(r.records()) == 1 })
	stop()
	if rec := r.records()[0]; rec.Outcome != "lease-lost" {
		t.Fatalf("%+v", rec)
	}
	pidGone(t, r.sh.PID)
	if last := r.fake.Last(jobID); last.State != "running" {
		t.Fatalf("租約丟了之後不能再回報 done/failed:%+v", last)
	}
}

func TestLeaseLostAtStartDoesNotRun(t *testing.T) {
	r := newRig(t, pipetest.ModeOK)
	r.fake.Lost[jobID] = true
	r.fake.Add(jobJSON(jobID, "batch", 600))
	stop := r.start(t)
	waitFor(t, "有紀錄", func() bool { return len(r.records()) == 1 })
	stop()
	if rec := r.records()[0]; rec.Outcome != "lease-lost" {
		t.Fatalf("%+v", rec)
	}
}

func TestAgentStoppedReportsFailedAndKills(t *testing.T) {
	r := newRig(t, pipetest.ModeSleep)
	r.fake.Add(jobJSON(jobID, "collect", 600))
	stop := r.start(t)
	waitFor(t, "子行程已啟動", func() bool { _, err := os.Stat(r.sh.PID); return err == nil })
	stop()
	last := r.fake.Last(jobID)
	if last.State != "failed" || last.Message != "agent stopped" {
		t.Fatalf("%+v", last)
	}
	pidGone(t, r.sh.PID)
	if recs := r.records(); len(recs) != 1 || recs[0].Outcome != "stopped" {
		t.Fatalf("%+v", recs)
	}
}

func TestFailedJobReported(t *testing.T) {
	r := newRig(t, pipetest.ModeFail)
	r.fake.Add(jobJSON(jobID, "batch", 600))
	stop := r.start(t)
	waitFor(t, "failed 回報", func() bool { l := r.fake.Last(jobID); return l != nil && l.State == "failed" })
	stop()
	if l := r.fake.Last(jobID); !strings.Contains(l.Message, "boom") {
		t.Fatalf("%+v", l)
	}
}

func TestJobsRunOneAtATimeInOrder(t *testing.T) {
	r := newRig(t, pipetest.ModeOK)
	a, b := "aaaaaaaa-0000-0000-0000-000000000001", "bbbbbbbb-0000-0000-0000-000000000002"
	r.fake.Add(jobJSON(a, "batch", 600))
	r.fake.Add(jobJSON(b, "collect", 600))
	stop := r.start(t)
	waitFor(t, "兩個都 done", func() bool {
		x, y := r.fake.Last(a), r.fake.Last(b)
		return x != nil && x.State == "done" && y != nil && y.State == "done"
	})
	stop()
	recs := r.records()
	if len(recs) != 2 || recs[0].ID != a || recs[1].ID != b {
		t.Fatalf("%+v", recs)
	}
}

func TestBadJobIDIgnored(t *testing.T) {
	r := newRig(t, pipetest.ModeOK)
	r.fake.Add(jobJSON("../evil", "batch", 600))
	stop := r.start(t)
	waitFor(t, "領走了", func() bool { return r.fake.NextCount() >= 2 })
	stop()
	if strings.Contains(r.fake.CallLog(), "evil") || len(r.records()) != 0 {
		t.Fatal(r.fake.CallLog())
	}
}

func TestNextErrorsAreSurfacedAndRetried(t *testing.T) {
	r := newRig(t, pipetest.ModeOK)
	r.fake.Token = "other" // 帶的 token 不對 → 401
	stop := r.start(t)
	waitFor(t, "錯誤被記下", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.errs) >= 2 && r.errs[0] != "" })
	stop()
}

// 最終回報遇到 5xx 重試;租約丟失(409)不重試
type flakyHost struct {
	mu    sync.Mutex
	fails int
	err   error
	calls []string
}

func (h *flakyHost) Next(string, []string) (*pipeline.Job, error) { return nil, nil }
func (h *flakyHost) Report(id string, r pipeline.Report) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, r.State)
	if r.State == "running" {
		return nil
	}
	if h.fails > 0 {
		h.fails--
		return errors.New("HTTP 500")
	}
	return h.err
}

type fixedRunner struct{ rep pipeline.Report }

func (f fixedRunner) Execute(context.Context, pipeline.Job) pipeline.Report { return f.rep }

func TestFinalReportRetries(t *testing.T) {
	h := &flakyHost{fails: 2}
	ag := &pipeline.Agent{Host: h, Run: fixedRunner{pipeline.Report{State: "done", Message: "ok"}}, RetryWait: time.Millisecond}
	ag.Handle(context.Background(), pipeline.Job{ID: jobID, Kind: "batch", Lease: 60})
	if strings.Join(h.calls, ",") != "running,done,done,done" {
		t.Fatal(h.calls)
	}
	h = &flakyHost{err: fmt.Errorf("%w", pipeline.ErrLeaseLost)}
	ag = &pipeline.Agent{Host: h, Run: fixedRunner{pipeline.Report{State: "done"}}, RetryWait: time.Millisecond}
	ag.Handle(context.Background(), pipeline.Job{ID: jobID, Kind: "batch", Lease: 60})
	if strings.Join(h.calls, ",") != "running,done" {
		t.Fatalf("409 不重試:%v", h.calls)
	}
}

// assertAgent 收到的每一筆回報都帶代理名稱(雲端比對領工作時的名稱,不符回 409)
func (r *rig) assertAgent(t *testing.T, id string) {
	t.Helper()
	reports := r.fake.All(id)
	if len(reports) == 0 {
		t.Fatal("沒有任何回報")
	}
	for _, rep := range reports {
		if rep.Agent != r.ag.Name {
			t.Fatalf("回報沒帶代理名稱:%+v", rep)
		}
	}
}

func (r *rig) heartbeatSays(id, want string) bool {
	for _, rep := range r.fake.All(id) {
		if rep.State == pipeline.StateRunning && strings.Contains(rep.Message, want) {
			return true
		}
	}
	return false
}

func TestStillProcessingStaysRunningThenDone(t *testing.T) {
	r := newRig(t, pipetest.ModeLater)
	r.ag.Run.(*pipeline.Executor).Cfg.CollectRetry = 300 * time.Millisecond // 比心跳間隔長,等待中看得到心跳
	r.fake.Add(jobJSON(jobID, "collect", 600))
	stop := r.start(t)
	waitFor(t, "done", func() bool { l := r.fake.Last(jobID); return l != nil && l.State == "done" })
	stop()
	if !r.heartbeatSays(jobID, "still processing, will retry") {
		t.Fatalf("%+v", r.fake.All(jobID))
	}
	all := r.fake.All(jobID)
	for _, rep := range all[:len(all)-1] {
		if rep.State != pipeline.StateRunning {
			t.Fatalf("有結果前只能回報 running:%+v", rep)
		}
	}
	r.assertAgent(t, jobID)
}

// waiting 開一個永遠「還在處理」、重收間隔一小時的工作,等到代理進入等待
func waiting(t *testing.T) (*rig, func()) {
	t.Helper()
	r := newRig(t, pipetest.ModeStill)
	cfg := &r.ag.Run.(*pipeline.Executor).Cfg
	cfg.CollectRetry, cfg.CollectMaxWait = time.Hour, 12*time.Hour
	r.fake.Add(jobJSON(jobID, "collect", 600))
	stop := r.start(t)
	waitFor(t, "等待中的心跳", func() bool { return r.heartbeatSays(jobID, "still processing") })
	return r, stop
}

func TestLeaseLostWhileWaitingDropsJob(t *testing.T) {
	r, stop := waiting(t)
	r.fake.SetLost(jobID)
	waitFor(t, "有紀錄", func() bool { return len(r.records()) == 1 })
	stop()
	if rec := r.records()[0]; rec.Outcome != "lease-lost" {
		t.Fatalf("%+v", rec)
	}
	if last := r.fake.Last(jobID); last.State != pipeline.StateRunning || r.sh.Runs() != 1 {
		t.Fatalf("租約丟了不能再回報或重收(跑了 %d 次):%+v", r.sh.Runs(), last)
	}
}

func TestAgentStoppedWhileWaiting(t *testing.T) {
	r, stop := waiting(t)
	stop()
	if last := r.fake.Last(jobID); last.State != "failed" || last.Message != "agent stopped" {
		t.Fatalf("%+v", last)
	}
	if recs := r.records(); len(recs) != 1 || recs[0].Outcome != "stopped" || r.sh.Runs() != 1 {
		t.Fatalf("%+v", recs)
	}
	r.assertAgent(t, jobID) // 心跳與「agent stopped」都帶名稱
}

// 最終回報沒被接受時,本機紀錄不能寫成 done:409(工作被取消)= lease-lost、一直 5xx = unreported
func TestFinalReportOutcomeRecordedTruthfully(t *testing.T) {
	for _, c := range []struct {
		host *flakyHost
		want string
	}{
		{&flakyHost{err: fmt.Errorf("%w", pipeline.ErrLeaseLost)}, "lease-lost"},
		{&flakyHost{fails: 99}, "unreported"},
		{&flakyHost{fails: 1}, "done"},
	} {
		var rec pipeline.Record
		ag := &pipeline.Agent{Host: c.host, Run: fixedRunner{pipeline.Report{State: "done", Message: "ok"}}, RetryWait: time.Millisecond,
			OnRecord: func(r pipeline.Record) { rec = r }}
		ag.Handle(context.Background(), pipeline.Job{ID: jobID, Kind: "batch", Lease: 60})
		if rec.Outcome != c.want {
			t.Errorf("要記 %s:%+v", c.want, rec)
		}
	}
}

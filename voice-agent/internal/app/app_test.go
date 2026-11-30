package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"omixor-voice-agent/internal/host/hosttest"
	"omixor-voice-agent/internal/pipeline/pipetest"
	"omixor-voice-agent/internal/store"
)

const jobID = "11111111-2222-3333-4444-555555555555"

type rig struct {
	e    *env
	out  *bytes.Buffer
	errw *bytes.Buffer
	sh   pipetest.Shuttle
	fake *hosttest.Server
	npm  string
	root string
}

// newRig 本機資料夾、omixor 登入資料、假 shuttle、假 server 都在暫存資料夾
func newRig(t *testing.T) *rig {
	t.Helper()
	sh := pipetest.NewShuttle(t)
	fake, srv := hosttest.New(t)
	root := t.TempDir()
	t.Setenv("OMIXOR_VOICE_AGENT_DIR", filepath.Join(root, "agent"))
	t.Setenv("OMIXOR_CONFIG_DIR", filepath.Join(root, "omixor"))
	t.Setenv("OMIXOR_CREDENTIALS", filepath.Join(root, "cred.json"))
	t.Setenv("OMIXOR_SERVER", "")
	b, _ := json.Marshal(map[string]string{"server": srv.URL, "token": "tok-123"})
	if err := os.WriteFile(filepath.Join(root, "cred.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{out: &bytes.Buffer{}, errw: &bytes.Buffer{}, sh: sh, fake: fake, npm: pipetest.FakeNPM(t), root: root}
	r.e = &env{dir: d, out: r.out, errw: r.errw, deps: Deps{
		Environ: sh.Environ(pipetest.ModeOK), PathFn: func() string { return pipetest.SysPath },
		Idle: 20 * time.Millisecond, Busy: 5 * time.Millisecond, Heartbeat: 50 * time.Millisecond, RetryWait: 5 * time.Millisecond}}
	return r
}

func (r *rig) configure(t *testing.T) {
	t.Helper()
	for _, a := range [][]string{{"org", "o1"}, {"shuttle", r.sh.Root}, {"command", r.npm}, {"agent-name", "my agent"}} {
		if err := r.e.config(a); err != nil {
			t.Fatal(a, err)
		}
	}
}

func TestConfigValidationAndPerms(t *testing.T) {
	r := newRig(t)
	r.configure(t)
	for _, a := range [][]string{{"server", "https://x.example/"}, {"bucket", "shuttle-voice"}, {"batch-timeout", "45"}, {"collect-timeout", "12"}, {"collect-retry", "90s"}, {"collect-max-wait", "120"}} {
		if err := r.e.config(a); err != nil {
			t.Fatal(a, err)
		}
	}
	s, _ := r.e.dir.LoadSettings()
	want := store.Settings{Org: "o1", Server: "https://x.example", AgentName: "my agent", ShuttlePath: r.sh.Root, NPMCommand: r.npm, Bucket: "shuttle-voice", BatchTimeoutMinutes: 45, CollectTimeoutMinutes: 12,
		CollectRetrySeconds: 90, CollectMaxWaitSeconds: 7200}
	if s != want {
		t.Fatalf("%+v", s)
	}
	if st, _ := os.Stat(r.e.dir.Path("settings.json")); st.Mode().Perm() != 0o600 {
		t.Fatalf("設定檔要 0600:%o", st.Mode().Perm())
	}
	// 不合法的被拒絕且不改檔
	notShuttle := t.TempDir()
	noLive := t.TempDir()
	os.WriteFile(filepath.Join(noLive, "package.json"), []byte("{}"), 0o644)
	for _, a := range [][]string{
		{"org", "../x"}, {"org"}, {"server", "ftp://x"}, {"server", "not a url"}, {"agent-name", strings.Repeat("x", 61)}, {"agent-name", "a/b"},
		{"shuttle", "relative/path"}, {"shuttle", filepath.Join(r.root, "nope")}, {"shuttle", notShuttle}, {"shuttle", noLive},
		{"shuttle", r.root}, // 包住 omixor 與代理的資料夾
		{"shuttle", r.e.dir.Root}, {"shuttle", filepath.Join(r.root, "omixor")},
		{"command", "npm run evil"}, {"command", "../npm"}, {"command", "/no/such/npm"},
		{"bucket", "Bad Bucket!"}, {"batch-timeout", "0"}, {"batch-timeout", "999"}, {"collect-timeout", "x"}, {"nope", "1"},
		{"collect-retry", "29s"}, {"collect-retry", "-5m"}, {"collect-retry", "soon"}, {"collect-retry"}, {"collect-max-wait", "10s"}, {"collect-max-wait", "200h"},
	} {
		if err := r.e.config(a); err == nil {
			t.Errorf("要拒絕:%v", a)
		}
	}
	if s2, _ := r.e.dir.LoadSettings(); s2 != want {
		t.Fatalf("被拒絕的設定不能寫進去:%+v", s2)
	}
	r.out.Reset()
	if err := r.e.config(nil); err != nil || !strings.Contains(r.out.String(), r.sh.Root) || !strings.Contains(r.out.String(), "my agent") || !strings.Contains(r.out.String(), "每 1m30s 重收,最多等 2h0m0s") {
		t.Fatalf("%v\n%s", err, r.out)
	}
}

func TestRunEndToEnd(t *testing.T) {
	r := newRig(t)
	r.configure(t)
	r.fake.Add(`{"id":"` + jobID + `","kind":"collect","script":"` + pipetest.ScriptRel + `","options":{},"lease":600}`)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- r.e.run(ctx, nil) }()
	waitFor(t, "done 回報", func() bool { l := r.fake.Last(jobID); return l != nil && l.State == "done" })
	// 狀態檔:執行中時存在,不含憑證
	waitFor(t, "狀態檔", func() bool { _, ok := r.e.liveState(); return !ok && fileExists(r.e.dir.Path(stateFile)) })
	if b, _ := os.ReadFile(r.e.dir.Path(stateFile)); strings.Contains(string(b), "tok-123") || !strings.Contains(string(b), `"agent": "my agent"`) {
		t.Fatalf("%s", b)
	}
	cancel()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if fileExists(r.e.dir.Path(stateFile)) {
		t.Fatal("結束後狀態檔要刪掉")
	}
	for _, rep := range r.fake.All(jobID) {
		if rep.Agent != "my agent" {
			t.Fatalf("回報要帶設定的代理名稱:%+v", rep)
		}
	}
	jobs := r.e.dir.LoadJobs()
	if len(jobs) != 1 || jobs[0].ID != jobID || jobs[0].Outcome != "done" || jobs[0].Files != 2 {
		t.Fatalf("%+v", jobs)
	}
	if body := r.fake.FirstNext(); body["agent"] != "my agent" {
		t.Fatalf("%v", body)
	}
	// status、log
	r.out.Reset()
	if err := r.e.status(nil); err != nil || !strings.Contains(r.out.String(), "沒有在執行") || !strings.Contains(r.out.String(), "me@example.com") || !strings.Contains(r.out.String(), jobID) {
		t.Fatalf("%v\n%s", err, r.out)
	}
	r.out.Reset()
	if err := r.e.log([]string{"--job", jobID}); err != nil || !strings.Contains(r.out.String(), "收到 2 段") {
		t.Fatalf("%v\n%s", err, r.out)
	}
	r.out.Reset()
	if err := r.e.log([]string{"--json"}); err != nil || !strings.Contains(r.out.String(), jobID) {
		t.Fatalf("%v\n%s", err, r.out)
	}
	if err := r.e.log([]string{"--job", "nope"}); err == nil {
		t.Fatal("找不到要錯誤")
	}
	for _, leak := range []string{"gk-secret-value-98765", "omx_must_not_leak"} {
		if b, _ := os.ReadFile(r.e.dir.Path("jobs.log")); strings.Contains(string(b), leak) {
			t.Fatalf("日誌外洩 %s", leak)
		}
	}
}

func TestRunNeedsConfigAndLogin(t *testing.T) {
	r := newRig(t)
	if err := r.e.run(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "組織") {
		t.Fatalf("%v", err)
	}
	_ = r.e.config([]string{"org", "o1"})
	if err := r.e.run(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "旁白專案") {
		t.Fatalf("%v", err)
	}
	r.configure(t)
	os.Remove(filepath.Join(r.root, "cred.json"))
	if err := r.e.run(context.Background(), nil); err == nil {
		t.Fatal("沒登入要錯誤")
	}
}

// 同一台只能有一個代理(狀態檔的 pid 還活著、剛更新過)
func TestSecondInstanceRefused(t *testing.T) {
	r := newRig(t)
	r.configure(t)
	if err := store.WriteJSON(r.e.dir.Path(stateFile), state{PID: os.Getppid(), UpdatedAt: time.Now().UTC(), Org: "o1"}); err != nil {
		t.Fatal(err)
	}
	if err := r.e.run(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "已有代理在執行") {
		t.Fatalf("%v", err)
	}
	// pid 已死或狀態檔太舊:不算在執行
	if err := store.WriteJSON(r.e.dir.Path(stateFile), state{PID: os.Getppid(), UpdatedAt: time.Now().Add(-time.Hour).UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.e.liveState(); ok {
		t.Fatal("太舊的狀態檔不算")
	}
	if err := store.WriteJSON(r.e.dir.Path(stateFile), state{PID: 1 << 22, UpdatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.e.liveState(); ok {
		t.Fatal("pid 不存在不算")
	}
}

func TestStopTerminatesRunningAgent(t *testing.T) {
	r := newRig(t)
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go cmd.Wait() // 收屍,pidAlive 才會變 false
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	if err := store.WriteJSON(r.e.dir.Path(stateFile), state{PID: cmd.Process.Pid, UpdatedAt: time.Now().UTC(), Org: "o1"}); err != nil {
		t.Fatal(err)
	}
	if err := r.e.stop(); err != nil || !strings.Contains(r.out.String(), "已結束") {
		t.Fatalf("%v %s", err, r.out)
	}
	r.out.Reset()
	if err := r.e.stop(); err != nil || !strings.Contains(r.out.String(), "沒有在執行") {
		t.Fatalf("%v %s", err, r.out)
	}
}

// 真的送 SIGTERM:進行中的工作回報 failed「agent stopped」、子行程被終止、狀態檔刪掉、Run 正常結束
func TestRunSIGTERMGraceful(t *testing.T) {
	r := newRig(t)
	r.configure(t)
	t.Setenv("VOICE_FAKE_MODE", pipetest.ModeSleep)
	t.Setenv("VOICE_FAKE_OUT", r.sh.Out)
	t.Setenv("VOICE_FAKE_PID", r.sh.PID)
	r.fake.Add(`{"id":"` + jobID + `","kind":"batch","script":"` + pipetest.ScriptRel + `","options":{},"lease":600}`)
	errc := make(chan error, 1)
	go func() { errc <- Run([]string{"run", "--interval", "20ms"}, r.out, r.errw) }()
	waitFor(t, "子行程已啟動", func() bool { return fileExists(r.sh.PID) && r.fake.Beat(jobID) >= 1 })
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("SIGTERM 後沒有結束")
	}
	if l := r.fake.Last(jobID); l.State != "failed" || l.Message != "agent stopped" {
		t.Fatalf("%+v", l)
	}
	b, _ := os.ReadFile(r.sh.PID)
	var pid int
	for _, c := range strings.TrimSpace(string(b)) {
		pid = pid*10 + int(c-'0')
	}
	waitFor(t, "子行程被終止", func() bool { return syscall.Kill(pid, 0) != nil })
	if fileExists(r.e.dir.Path(stateFile)) {
		t.Fatal("狀態檔要刪掉")
	}
	if jobs := r.e.dir.LoadJobs(); len(jobs) != 1 || jobs[0].Outcome != "stopped" {
		t.Fatalf("%+v", jobs)
	}
}

func TestHelpAndUnknown(t *testing.T) {
	var out, errw bytes.Buffer
	if err := Run([]string{"help"}, &out, &errw); err != nil || !strings.Contains(out.String(), "omixor-voice-agent") {
		t.Fatal(err)
	}
	t.Setenv("OMIXOR_VOICE_AGENT_DIR", t.TempDir())
	if err := Run([]string{"nope"}, &out, &errw); err == nil {
		t.Fatal("不認識的指令要錯誤")
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等不到:%s", what)
}

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/testutil"

	"omixor-runner/internal/host"
	"omixor-runner/internal/host/hosttest"
	"omixor-runner/internal/runner"
	"omixor-runner/internal/runner/runnertest"
	"omixor-runner/internal/store"
)

// testEnv 本機資料夾與登入資料都在暫存資料夾;claude 換成假的(不真的呼叫)
func testEnv(t *testing.T, serverURL string) (*env, *bytes.Buffer, *runnertest.Claude) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("OMIXOR_RUNNER_DIR", filepath.Join(root, "runner"))
	t.Setenv("OMIXOR_CONFIG_DIR", filepath.Join(root, "omixor"))
	t.Setenv("OMIXOR_CREDENTIALS", filepath.Join(root, "cred.json"))
	t.Setenv("OMIXOR_SERVER", "")
	t.Setenv("OMIXOR_CLAUDE_BIN", "")
	if serverURL != "" {
		b, _ := json.Marshal(map[string]string{"server": serverURL, "token": "tok-123"})
		if err := os.WriteFile(filepath.Join(root, "cred.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	fc := &runnertest.Claude{}
	out := &bytes.Buffer{}
	e := &env{dir: d, out: out, errw: &bytes.Buffer{}, deps: runner.Deps{
		Run:        fc.Run,
		Find:       func() string { return "/fake/bin/claude" },
		AuthStatus: func(context.Context, string) ([]byte, error) { return []byte(`{"loggedIn":true}`), nil },
		Logf:       func(string, ...any) {},
	}}
	return e, out, fc
}

// 允許遠端啟動預設關,只能明確打開
func TestConfigRemoteDefaultsOff(t *testing.T) {
	e, _, _ := testEnv(t, "")
	if s, _ := e.dir.LoadSettings(); s.RemoteStart {
		t.Fatal("預設要是關的")
	}
	if err := e.config([]string{"remote", "maybe"}); err == nil {
		t.Fatal("只收 on、off")
	}
	for v, want := range map[string]bool{"on": true, "off": false} {
		if err := e.config([]string{"remote", v}); err != nil {
			t.Fatal(err)
		}
		if s, _ := e.dir.LoadSettings(); s.RemoteStart != want {
			t.Fatalf("remote %s:%+v", v, s)
		}
	}
}

func TestConfigOrgAndAgent(t *testing.T) {
	e, out, _ := testEnv(t, "")
	work := t.TempDir()
	for _, a := range [][]string{
		{"org", "o1"},
		{"server", "https://x.example/"},
		{"agent", "narrator", "--auto", "on", "--model", "sonnet", "--effort", "high", "--workdir", work, "--allow-bash", "on", "--timeout", "20"},
	} {
		if err := e.config(a); err != nil {
			t.Fatal(a, err)
		}
	}
	s, _ := e.dir.LoadSettings()
	if s.Org != "o1" || s.Server != "https://x.example" {
		t.Fatalf("%+v", s)
	}
	var f runner.ConfigFile
	if err := e.dir.Read("o1", runner.ConfigFileName, &f); err != nil {
		t.Fatal(err)
	}
	c := f.Agents["narrator"]
	if !c.AutoRun || c.Model != "sonnet" || c.Effort != "high" || c.Workdir != work || !c.AllowBash || c.TimeoutMinutes != 20 {
		t.Fatalf("%+v", c)
	}
	if st, _ := os.Stat(filepath.Join(e.dir.Root, "orgs", "o1", runner.ConfigFileName)); st.Mode().Perm() != 0o600 {
		t.Fatalf("設定檔要 0600:%o", st.Mode().Perm())
	}
	// 只改有給的欄位
	if err := e.config([]string{"agent", "narrator", "--auto", "off"}); err != nil {
		t.Fatal(err)
	}
	_ = e.dir.Read("o1", runner.ConfigFileName, &f)
	if c := f.Agents["narrator"]; c.AutoRun || c.Model != "sonnet" {
		t.Fatalf("其他欄位要保留:%+v", c)
	}
	out.Reset()
	if err := e.config(nil); err != nil || !strings.Contains(out.String(), "角色 narrator") || !strings.Contains(out.String(), "o1") {
		t.Fatalf("%v\n%s", err, out)
	}
	// 不合法的設定被拒絕且不存檔
	for _, a := range [][]string{
		{"agent", "narrator", "--workdir", "relative"},
		{"agent", "narrator", "--effort", "turbo"},
		{"agent", "narrator", "--auto", "maybe"},
		{"agent"},
		{"nope"},
	} {
		if err := e.config(a); err == nil {
			t.Errorf("要拒絕:%v", a)
		}
	}
	_ = e.dir.Read("o1", runner.ConfigFileName, &f)
	if f.Agents["narrator"].Workdir != work {
		t.Fatal("被拒絕的設定不能寫進去")
	}
}

// 沒有工作資料夾時開 Bash 要明講失敗;清掉工作資料夾連帶關掉 Bash 要提醒
func TestConfigAllowBashNeedsWorkdir(t *testing.T) {
	e, out, _ := testEnv(t, "")
	_ = e.config([]string{"org", "o1"})
	err := e.config([]string{"agent", "narrator", "--allow-bash", "on"})
	if err == nil || !strings.Contains(err.Error(), "--workdir") {
		t.Fatalf("要拒絕並說明要給工作資料夾:%v", err)
	}
	var f runner.ConfigFile
	_ = e.dir.Read("o1", runner.ConfigFileName, &f)
	if _, ok := f.Agents["narrator"]; ok {
		t.Fatal("被拒絕的設定不能寫進去")
	}
	if err := e.config([]string{"agent", "narrator", "--workdir", t.TempDir(), "--allow-bash", "on"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := e.config([]string{"agent", "narrator", "--workdir", ""}); err != nil || !strings.Contains(out.String(), "已一併關閉允許 Bash") {
		t.Fatalf("要提醒 Bash 被關掉:%v\n%s", err, out)
	}
}

// 工作資料夾不能包住 runner 自己的資料夾
func TestConfigRejectsWorkdirContainingRunnerData(t *testing.T) {
	e, _, _ := testEnv(t, "")
	if err := os.MkdirAll(e.dir.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = e.config([]string{"org", "o1"})
	if err := e.config([]string{"agent", "narrator", "--workdir", filepath.Dir(e.dir.Root)}); err == nil {
		t.Fatal("包住資料夾要拒絕")
	}
}

func TestLogListAndDetail(t *testing.T) {
	e, out, _ := testEnv(t, "")
	_ = e.config([]string{"org", "o1"})
	l := runner.RunLog{RunID: "T-1-1", TaskID: "T-1", Title: "寫旁白", AgentName: "旁白", Outcome: "done", ReportedBy: "runner",
		StartedAt: model.Time{Time: time.Now()}, Entries: []runner.RunLogEntry{{Kind: "start", Text: "開始執行", At: model.Time{Time: time.Now()}}}}
	if err := e.dir.Write("o1", runner.RunLogFileName, runner.RunLogFile{Runs: []runner.RunLog{l}}); err != nil {
		t.Fatal(err)
	}
	if err := e.log(nil); err != nil || !strings.Contains(out.String(), "T-1「寫旁白」") {
		t.Fatalf("%v\n%s", err, out)
	}
	out.Reset()
	if err := e.log([]string{"--task", "T-1"}); err != nil || !strings.Contains(out.String(), "開始執行") {
		t.Fatalf("%v\n%s", err, out)
	}
	out.Reset()
	if err := e.log([]string{"--run", "T-1-1", "--json"}); err != nil || !strings.Contains(out.String(), `"runId": "T-1-1"`) {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := e.log([]string{"--task", "T-none"}); err == nil {
		t.Fatal("找不到要回錯誤")
	}
}

// 沒登入也能 status(顯示 claude 與本機設定);沒指定組織的指令會說明怎麼做
func TestStatusOffline(t *testing.T) {
	e, out, _ := testEnv(t, "")
	if err := e.status(nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"沒有在執行", "claude:已登入", "還沒登入"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("少了 %q:\n%s", want, out)
		}
	}
	if err := e.log(nil); err == nil || !strings.Contains(err.Error(), "組織") {
		t.Fatalf("沒組織要說明:%v", err)
	}
	if err := e.run(context.Background(), nil); err == nil {
		t.Fatal("沒登入不能 run")
	}
}

// run:領取假 server 上的任務、假 claude 執行、回報;狀態檔存在期間拒絕第二個 run,結束後移除;stop 沒有在跑時說明
func TestRunStatusStop(t *testing.T) {
	f, srv := hosttest.New(t)
	e, out, fc := testEnv(t, srv.URL)
	_ = e.config([]string{"org", "o1"})
	if err := e.config([]string{"agent", "narrator", "--auto", "on"}); err != nil {
		t.Fatal(err)
	}
	e.deps.Interval = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.run(ctx, []string{"--server", srv.URL}) }()
	testutil.WaitFor(t, func() bool { return strings.Contains(f.CallLog(), "worker/report") }, "worker/report 呼叫")
	if fc.NumCalls() == 0 {
		t.Fatal("要啟動(假的)claude")
	}
	// 狀態檔(pid 是自己,liveState 不算;改成父程序模擬另一個 runner 在跑)
	var st state
	testutil.WaitFor(t, func() bool { return store.ReadJSON(e.dir.Path(stateFile), &st) == nil }, "狀態檔寫好")
	if st.PID != os.Getpid() || st.Org != "o1" {
		t.Fatalf("%+v", st)
	}
	st.PID = os.Getppid()
	st.UpdatedAt = model.Time{Time: time.Now()}
	_ = store.WriteJSON(e.dir.Path(stateFile), st)
	if err := (&env{dir: e.dir, out: out, errw: out, deps: e.deps}).run(context.Background(), []string{"--server", srv.URL}); err == nil || !strings.Contains(err.Error(), "已有 runner") {
		t.Fatalf("已有 runner 在跑要拒絕:%v", err)
	}
	out.Reset()
	_ = e.status([]string{"--server", srv.URL})
	if !strings.Contains(out.String(), "執行中") || !strings.Contains(out.String(), "narrator") {
		t.Fatalf("%s", out)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.dir.Path(stateFile)); !os.IsNotExist(err) {
		t.Fatal("結束後要移除狀態檔")
	}
	out.Reset()
	if err := e.stop(); err != nil || !strings.Contains(out.String(), "沒有在執行") {
		t.Fatalf("%v %s", err, out)
	}
}

func TestUnknownCommandAndHelp(t *testing.T) {
	t.Setenv("OMIXOR_RUNNER_DIR", t.TempDir())
	var out, errw bytes.Buffer
	if err := Run([]string{"help"}, &out, &errw); err != nil || !strings.Contains(out.String(), "omixor-runner login") {
		t.Fatal(err)
	}
	if err := Run([]string{"bogus"}, &out, &errw); err == nil {
		t.Fatal("不認識的指令要回錯誤")
	}
}

func TestConfigLogsDefaultsOn(t *testing.T) {
	e := &env{dir: store.Dir{Root: t.TempDir()}, out: io.Discard, errw: io.Discard}
	h := &host.Server{Dir: e.dir}
	if !h.LogUploadAllowed() {
		t.Fatal("預設要上傳(現在的行為)")
	}
	for _, bad := range [][]string{{"logs"}, {"logs", "maybe"}, {"logs", "on", "off"}} {
		if err := e.config(bad); err == nil {
			t.Fatalf("%v 要回錯誤", bad)
		}
	}
	for _, v := range []string{"off", "on"} {
		if err := e.config([]string{"logs", v}); err != nil {
			t.Fatal(err)
		}
		if h.LogUploadAllowed() != (v == "on") {
			t.Fatal("logs " + v)
		}
	}
}

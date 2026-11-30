package pipeline_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"omixor-voice-agent/internal/pipeline"
	"omixor-voice-agent/internal/pipeline/pipetest"
)

func executor(t *testing.T, s pipetest.Shuttle, mode string) *pipeline.Executor {
	t.Helper()
	return &pipeline.Executor{
		// 重收間隔與總上限一定給短的:不給就是 5 分鐘、12 小時,測試會卡住
		Cfg: pipeline.Config{Shuttle: s.Root, NPM: pipetest.FakeNPM(t), Protected: []string{filepath.Join(t.TempDir(), "protected")},
			CollectRetry: 20 * time.Millisecond, CollectMaxWait: time.Minute},
		Environ: s.Environ(mode),
		PathFn:  func() string { return pipetest.SysPath },
	}
}

func job(kind, script string, opts string) pipeline.Job {
	j := pipeline.Job{ID: "11111111-2222-3333-4444-555555555555", Kind: kind, Script: script, Lease: 600}
	if opts != "" {
		j.Options = json.RawMessage(opts)
	}
	return j
}

func sha(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func outFile(t *testing.T, s pipetest.Shuttle) string {
	t.Helper()
	b, err := os.ReadFile(s.Out)
	if err != nil {
		t.Fatalf("假 npm 沒被執行:%v", err)
	}
	return string(b)
}

func TestBatchHappy(t *testing.T) {
	s := pipetest.NewShuttle(t)
	rep := executor(t, s, pipetest.ModeOK).Execute(context.Background(), job("batch", pipetest.ScriptRel, ""))
	if rep.State != "done" || len(rep.Result.Files) != 0 || !strings.Contains(rep.Message, "送出") {
		t.Fatalf("%+v", rep)
	}
	out := outFile(t, s)
	if !strings.Contains(out, "ARGS: run --silent voice -- launch/1.json --batch\n") {
		t.Fatalf("參數不對:%s", out)
	}
	if !strings.Contains(out, "PWD: "+s.Web+"\n") {
		t.Fatalf("要在 web/ 執行:%s", out)
	}
	// 環境:只傳白名單,絕不帶 OMIXOR_*;shuttle 自己的金鑰要帶進去(它需要);PATH 用給的
	for _, bad := range []string{"OMIXOR_TOKEN", "omx_must_not_leak", "UNRELATED_VAR"} {
		if strings.Contains(out, bad) {
			t.Fatalf("不該傳進子行程:%s", bad)
		}
	}
	for _, want := range []string{"GEMINI_API_KEY=gk-secret-value-98765", "PATH=" + pipetest.SysPath, "NO_COLOR=1", "FORCE_COLOR=0", "HOME=/home/test"} {
		if !strings.Contains(out, want) {
			t.Fatalf("缺 %s:%s", want, out)
		}
	}
}

func TestBatchAllAndLimit(t *testing.T) {
	s := pipetest.NewShuttle(t)
	rep := executor(t, s, pipetest.ModeOK).Execute(context.Background(), job("batch", "", `{"all":true,"limit":5}`))
	if rep.State != "done" {
		t.Fatalf("%+v", rep)
	}
	if !strings.Contains(outFile(t, s), "ARGS: run --silent voice -- --all --limit 5 --batch\n") {
		t.Fatal(outFile(t, s))
	}
	// 沒有 script 又不是 all:拒絕
	if rep := executor(t, s, pipetest.ModeOK).Execute(context.Background(), job("batch", "", "")); rep.State != "failed" {
		t.Fatalf("%+v", rep)
	}
}

func TestBatchNothingMissing(t *testing.T) {
	s := pipetest.NewShuttle(t)
	rep := executor(t, s, pipetest.ModeNothing).Execute(context.Background(), job("batch", pipetest.ScriptRel, ""))
	if rep.State != "done" || !strings.Contains(rep.Message, "沒有缺的旁白") {
		t.Fatalf("%+v", rep)
	}
}

func TestCollectHappyFilesAndAudio(t *testing.T) {
	s := pipetest.NewShuttle(t)
	old := s.Read(t, pipetest.ScriptRel)
	x := executor(t, s, pipetest.ModeOK)
	x.Cfg.Bucket = "shuttle-voice"
	rep := x.Execute(context.Background(), job("collect", pipetest.ScriptRel, ""))
	if rep.State != "done" {
		t.Fatalf("%+v", rep)
	}
	if !strings.Contains(outFile(t, s), "ARGS: run --silent voice -- --collect\n") {
		t.Fatal(outFile(t, s))
	}
	r := rep.Result
	if len(r.Files) != 2 {
		t.Fatalf("要有 1.voice.json 與 2.voice.json:%+v", r.Files)
	}
	f := r.Files[0]
	after := s.Read(t, pipetest.ScriptRel)
	if f.Path != pipetest.ScriptRel || f.Before != old || f.After != after || f.SHA256 != sha(after) {
		t.Fatalf("%+v", f)
	}
	if n := r.Files[1]; n.Path != "web/src/content/live/launch/2.voice.json" || n.Before != "" || n.SHA256 != sha(n.After) {
		t.Fatalf("新檔 before 要是空字串:%+v", n)
	}
	// 音檔:輸出裡的 GCS 網址(aaa)留下;evil 網址(兩個)丟掉;bbb 沒出現在輸出,用 bucket 組出來;old 不是新的
	got := map[string]pipeline.Audio{}
	for _, a := range r.Audio {
		got[a.URL] = a
	}
	if len(got) != 2 {
		t.Fatalf("%+v", r.Audio)
	}
	if a := got["https://storage.googleapis.com/shuttle-voice/launch/aaa.mp3"]; a.Segment != "launch/aaa.mp3" || a.Seconds != 1.5 {
		t.Fatalf("%+v", a)
	}
	if a := got["https://storage.googleapis.com/shuttle-voice/launch/bbb.mp3"]; a.Seconds != 2.5 {
		t.Fatalf("%+v", a)
	}
	if strings.Contains(r.Log, "evil.example.com/steal") == false {
		t.Log("log 保留原輸出供檢視")
	}
	if !strings.Contains(r.Log, "略過非 storage.googleapis.com 的網址:evil.example.com") || !strings.Contains(r.Log, "storage.googleapis.com.evil.com") {
		t.Fatalf("被丟掉的網址要記一行:%s", r.Log)
	}
	if !strings.Contains(rep.Message, "2 份") || !strings.Contains(rep.Message, "段失敗") {
		t.Fatalf("%q", rep.Message)
	}
}

// 沒設 bucket 也能從輸出的網址推出 bucket(新段落 bbb 沒有網址時用同一個 bucket)
func TestCollectInfersBucketFromOutput(t *testing.T) {
	s := pipetest.NewShuttle(t)
	rep := executor(t, s, pipetest.ModeOK).Execute(context.Background(), job("collect", "", ""))
	if rep.State != "done" || len(rep.Result.Audio) != 2 {
		t.Fatalf("%+v", rep)
	}
}

// 還在處理:不回 done,本機等一段時間重收,有結果才回 done
func TestCollectStillProcessingRetriesUntilReady(t *testing.T) {
	s := pipetest.NewShuttle(t)
	var status []string
	ctx := pipeline.WithStatus(context.Background(), func(m string) { status = append(status, m) })
	rep := executor(t, s, pipetest.ModeLater).Execute(ctx, job("collect", pipetest.ScriptRel, ""))
	if rep.State != "done" || len(rep.Result.Files) != 2 || s.Runs() != 3 {
		t.Fatalf("跑了 %d 次:%+v", s.Runs(), rep)
	}
	if len(status) != 2 || !strings.Contains(status[0], "still processing, will retry") || !strings.Contains(status[0], "JOB_STATE_RUNNING") {
		t.Fatalf("%q", status)
	}
}

// stillCmd 立刻回「還在處理」的假指令(量等待時間用:不受啟動行程快慢影響),記下跑了幾次
type stillCmd struct{ runs int }

func (c *stillCmd) Run(context.Context, pipeline.Spec) pipeline.Output {
	c.runs++
	return pipeline.Output{Combined: "批次 batches/fake1 還在處理(JOB_STATE_RUNNING)"}
}

func TestCollectStillProcessingTimesOut(t *testing.T) {
	s := pipetest.NewShuttle(t)
	x, cmd := executor(t, s, ""), &stillCmd{}
	x.Cmd = cmd
	x.Cfg.CollectRetry, x.Cfg.CollectMaxWait = time.Hour, 300*time.Millisecond // 間隔比上限長:等到上限再收最後一次
	start := time.Now()
	rep := x.Execute(context.Background(), job("collect", pipetest.ScriptRel, ""))
	if rep.State != "failed" || !strings.Contains(rep.Message, "timed out waiting for generation") || len(rep.Result.Files) != 0 {
		t.Fatalf("%+v", rep)
	}
	if d := time.Since(start); d < 300*time.Millisecond || d > 10*time.Second || cmd.runs != 2 {
		t.Fatalf("等了 %s、跑了 %d 次", d, cmd.runs)
	}
}

func TestFailureReportsAndRedaction(t *testing.T) {
	s := pipetest.NewShuttle(t)
	rep := executor(t, s, pipetest.ModeFail).Execute(context.Background(), job("collect", pipetest.ScriptRel, ""))
	if rep.State != "failed" || !strings.Contains(rep.Message, "boom") || !strings.Contains(rep.Result.Log, "stdout line") {
		t.Fatalf("%+v", rep)
	}
	rep = executor(t, s, pipetest.ModeSecret).Execute(context.Background(), job("batch", pipetest.ScriptRel, ""))
	b, _ := json.Marshal(rep)
	for _, leak := range []string{"gk-secret-value-98765", "omx_abcdefghijkl1234"} {
		if strings.Contains(string(b), leak) {
			t.Fatalf("機密外洩:%s", leak)
		}
	}
	if !strings.Contains(rep.Result.Log, "key=***") {
		t.Fatalf("%s", rep.Result.Log)
	}
	// 找不到指令
	x := executor(t, s, "")
	x.Cfg.NPM = filepath.Join(t.TempDir(), "nope")
	if rep := x.Execute(context.Background(), job("batch", pipetest.ScriptRel, "")); rep.State != "failed" || !strings.Contains(rep.Message, "無法執行") {
		t.Fatalf("%+v", rep)
	}
	x.Cfg.NPM = "npm-not-installed-xyz"
	if rep := x.Execute(context.Background(), job("batch", pipetest.ScriptRel, "")); rep.State != "failed" || !strings.Contains(rep.Message, "找不到") {
		t.Fatalf("%+v", rep)
	}
}

func pidGone(t *testing.T, pidFile string) {
	t.Helper()
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("假 npm 沒寫 pid:%v", err)
	}
	var pid int
	for _, c := range strings.TrimSpace(string(b)) {
		pid = pid*10 + int(c-'0')
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("子行程 %d 還活著", pid)
}

func TestTimeoutKillsSubprocess(t *testing.T) {
	s := pipetest.NewShuttle(t)
	x := executor(t, s, pipetest.ModeSleep)
	x.Cfg.BatchTimeout = 3 * time.Second // 要長到假 npm 在忙碌的機器上也來得及寫出 pid
	start := time.Now()
	rep := x.Execute(context.Background(), job("batch", pipetest.ScriptRel, ""))
	if rep.State != "failed" || !strings.Contains(rep.Message, "逾時") || time.Since(start) > 20*time.Second {
		t.Fatalf("%+v %v", rep, time.Since(start))
	}
	pidGone(t, s.PID)
}

func TestCancelKillsSubprocess(t *testing.T) {
	s := pipetest.NewShuttle(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { // 等子行程真的跑起來(寫出 pid)才取消;一直沒出現也取消,由 pidGone 報錯
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if b, _ := os.ReadFile(s.PID); strings.HasSuffix(string(b), "\n") {
				break
			}
		}
		cancel()
	}()
	rep := executor(t, s, pipetest.ModeSleep).Execute(ctx, job("collect", pipetest.ScriptRel, ""))
	if rep.State != "failed" || !strings.Contains(rep.Message, "中止") {
		t.Fatalf("%+v", rep)
	}
	pidGone(t, s.PID)
}

func TestScriptPathRefusedBeforeRunning(t *testing.T) {
	s := pipetest.NewShuttle(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "x.voice.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "x.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 符號連結:live/link -> 專案外;live/launch/evil.voice.json -> 專案外的檔案
	if err := os.Symlink(outside, filepath.Join(s.Live, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "x.voice.json"), filepath.Join(s.Live, "launch", "evil.voice.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "x.json"), filepath.Join(s.Live, "launch", "evil.json")); err != nil {
		t.Fatal(err)
	}
	bad := []string{
		"", "../x.voice.json", "web/src/content/live/../../../../etc/passwd.voice.json", "/etc/x.voice.json", "web/src/content/live//x.voice.json",
		"web/src/content/live/launch/1.json", "web/src/content/live/a b.voice.json", "web/src/content/live/$(id).voice.json",
		"web/src/content/live/./launch/1.voice.json", "other/launch/1.voice.json", "web/src/content/live/launch/1.voice.json\n",
		"web/src/content/live/link/x.voice.json",         // 目錄符號連結跳出專案
		"web/src/content/live/launch/evil.voice.json",    // 檔案符號連結跳出專案
		"web/src/content/live/launch/missing.voice.json", // 腳本不存在
	}
	for _, sc := range bad {
		os.Remove(s.Out)
		rep := executor(t, s, pipetest.ModeOK).Execute(context.Background(), job("batch", sc, ""))
		if rep.State != "failed" {
			t.Errorf("要拒絕:%q → %+v", sc, rep)
		}
		if _, err := os.Stat(s.Out); err == nil {
			t.Errorf("被拒絕的 script 不能執行指令:%q", sc)
		}
	}
	// 不認識的種類、壞掉的 options
	if rep := executor(t, s, "").Execute(context.Background(), job("publish", pipetest.ScriptRel, "")); rep.State != "failed" {
		t.Fatal("kind 要拒絕")
	}
	if rep := executor(t, s, "").Execute(context.Background(), job("batch", pipetest.ScriptRel, `{"limit":"x"}`)); rep.State != "failed" {
		t.Fatal("options 要拒絕")
	}
	if rep := executor(t, s, "").Execute(context.Background(), job("batch", pipetest.ScriptRel, `{"limit":-1}`)); rep.State != "failed" {
		t.Fatal("limit 要拒絕")
	}
}

func TestOversizedFileRefused(t *testing.T) {
	s := pipetest.NewShuttle(t)
	rep := executor(t, s, pipetest.ModeBig).Execute(context.Background(), job("collect", pipetest.ScriptRel, ""))
	if rep.State != "failed" || !strings.Contains(rep.Message, "單檔上限") || (rep.Result != nil && len(rep.Result.Files) != 0) {
		t.Fatalf("%+v", rep)
	}
}

func TestTooManyFilesRefused(t *testing.T) {
	s := pipetest.NewShuttle(t)
	rep := executor(t, s, pipetest.ModeMany).Execute(context.Background(), job("collect", pipetest.ScriptRel, ""))
	if rep.State != "failed" || !strings.Contains(rep.Message, "最多 20") {
		t.Fatalf("%+v", rep)
	}
}

func TestLogTruncatedKeepsTail(t *testing.T) {
	s := pipetest.NewShuttle(t)
	rep := executor(t, s, pipetest.ModeFlood).Execute(context.Background(), job("collect", pipetest.ScriptRel, ""))
	if rep.State != "done" {
		t.Fatalf("%+v", rep)
	}
	l := rep.Result.Log
	if len(l) > pipeline.MaxLogBytes+64 || !strings.Contains(l, "END-OF-FLOOD") || !strings.Contains(l, "前面省略") {
		t.Fatalf("log %d 位元組", len(l))
	}
	if n := len([]rune(rep.Message)); n > pipeline.MaxMessageRunes {
		t.Fatalf("message %d 字", n)
	}
}

func TestValidateShuttle(t *testing.T) {
	s := pipetest.NewShuttle(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	prot := []string{filepath.Join(s.Root, "web", "src", "content", "live", "launch")} // 在專案裡面
	if _, err := pipeline.ValidateShuttle(s.Root, nil); err != nil {
		t.Fatal(err)
	}
	if sh, _ := pipeline.ValidateShuttle(s.Root, nil); sh.WorkDir != s.Web {
		t.Fatalf("%+v", sh)
	}
	// 沒有 web/package.json 但根目錄有:用根目錄
	os.Remove(filepath.Join(s.Web, "package.json"))
	s.Write(t, "package.json", "{}")
	if sh, err := pipeline.ValidateShuttle(s.Root, nil); err != nil || sh.WorkDir != s.Root {
		t.Fatalf("%+v %v", sh, err)
	}
	os.Remove(filepath.Join(s.Root, "package.json"))
	cases := map[string]struct {
		path string
		prot []string
	}{
		"空":          {"", nil},
		"相對":         {"shuttle", nil},
		"不存在":        {filepath.Join(s.Root, "nope"), nil},
		"沒有 package": {s.Root, nil},
		"包住受保護資料夾":   {s.Root, prot},
	}
	for name, c := range cases {
		if _, err := pipeline.ValidateShuttle(c.path, c.prot); err == nil {
			t.Errorf("%s 要拒絕", name)
		}
	}
	s.Write(t, "web/package.json", "{}")
	// 在受保護資料夾裡面、家目錄本身、家目錄的隱藏資料夾、沒有 live
	if _, err := pipeline.ValidateShuttle(s.Root, []string{filepath.Dir(s.Root)}); err == nil {
		t.Error("位在受保護資料夾裡面要拒絕")
	}
	if _, err := pipeline.ValidateShuttle(home, nil); err == nil {
		t.Error("家目錄本身要拒絕")
	}
	hidden := pipetest.Shuttle{Root: filepath.Join(home, ".config", "omixor", "proj")}
	hidden.Write(t, "web/package.json", "{}")
	hidden.Write(t, "web/src/content/live/x.json", "{}")
	if _, err := pipeline.ValidateShuttle(hidden.Root, nil); err == nil {
		t.Error("家目錄的隱藏資料夾要拒絕")
	}
	noLive := filepath.Join(t.TempDir(), "p")
	os.MkdirAll(noLive, 0o755)
	os.WriteFile(filepath.Join(noLive, "package.json"), []byte("{}"), 0o644)
	if _, err := pipeline.ValidateShuttle(noLive, nil); err == nil {
		t.Error("沒有 live 要拒絕")
	}
	// 符號連結指到受保護資料夾也要拒絕(比較的是解開後的路徑)
	link := filepath.Join(t.TempDir(), "lnk")
	os.Symlink(s.Root, link)
	if _, err := pipeline.ValidateShuttle(link, []string{s.Root}); err == nil {
		t.Error("符號連結解開後在受保護資料夾要拒絕")
	}
}

func TestBuildEnv(t *testing.T) {
	env := pipeline.BuildEnv([]string{"PATH=/x", "HOME=/h", "OMIXOR_TOKEN=a", "omixor_lower=b", "GOOGLE_APPLICATION_CREDENTIALS=/c.json", "RANDOM=1", "NO_COLOR=0"}, "/y")
	got := strings.Join(env, "|")
	if strings.Contains(got, "OMIXOR") || strings.Contains(got, "omixor") || strings.Contains(got, "RANDOM") || strings.Contains(got, "PATH=/x") || strings.Contains(got, "NO_COLOR=0") {
		t.Fatal(got)
	}
	for _, w := range []string{"HOME=/h", "GOOGLE_APPLICATION_CREDENTIALS=/c.json", "PATH=/y", "NO_COLOR=1", "FORCE_COLOR=0"} {
		if !strings.Contains(got, w) {
			t.Fatalf("缺 %s:%s", w, got)
		}
	}
}

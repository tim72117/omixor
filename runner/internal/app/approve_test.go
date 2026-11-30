package app

import (
	"strings"
	"testing"

	"omixor-runner/internal/host/hosttest"
	"omixor-runner/internal/runner"
)

// 有工作資料夾的角色:status 列出等擁有者開始;approve、start 要回答 y 才生效
func TestApproveAndStart(t *testing.T) {
	f, srv := hosttest.New(t)
	e, out, fc := testEnv(t, srv.URL)
	_ = e.config([]string{"org", "o1"})
	if err := e.config([]string{"agent", "narrator", "--auto", "on", "--workdir", t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "omixor-runner approve narrator") {
		t.Fatalf("要提示核可:%s", out)
	}
	cfg := func() runner.Config {
		var c runner.ConfigFile
		if err := e.dir.Read("o1", runner.ConfigFileName, &c); err != nil {
			t.Fatal(err)
		}
		return c.Agents["narrator"]
	}
	server := []string{"--server", srv.URL}

	out.Reset()
	if err := e.status(server); err != nil || !strings.Contains(out.String(), "等擁有者開始") || !strings.Contains(out.String(), "T-1") {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(f.CallLog(), "agent-tasks?origin=1&status=queued") {
		t.Fatalf("要向 server 要來源:%s", f.CallLog())
	}

	e.in = strings.NewReader("\n")
	if err := e.approve(append([]string{"narrator"}, server...)); err == nil || cfg().ApprovedRole != "" {
		t.Fatal("沒回答 y 不能核可")
	}
	e.in = strings.NewReader("y\n")
	if err := e.approve(append([]string{"narrator"}, server...)); err != nil || cfg().ApprovedRole == "" {
		t.Fatal("核可:", err)
	}
	if err := e.approve(append([]string{"nobody", "--yes"}, server...)); err == nil {
		t.Fatal("沒有的角色")
	}

	var a map[string]map[string]any
	e.in = strings.NewReader("n\n")
	if err := e.start(append([]string{"T-1"}, server...)); err == nil || e.dir.Read("o1", runner.StartApprovalsName, &a) == nil {
		t.Fatal("沒回答 y 不能開始")
	}
	out.Reset()
	if err := e.start(append([]string{"t-1", "--yes"}, server...)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "連到的留言") {
		t.Fatalf("要印出連到的內容:%s", out)
	}
	if err := e.dir.Read("o1", runner.StartApprovalsName, &a); err != nil || a["tasks"]["T-1"] == nil {
		t.Fatalf("要記下同意:%v %v", err, a)
	}
	if err := e.start(append([]string{"T-9", "--yes"}, server...)); err == nil {
		t.Fatal("沒有的任務")
	}
	if fc.NumCalls() != 0 {
		t.Fatal("指令本身不執行 claude")
	}
}

func TestPrintableStripsControl(t *testing.T) {
	if got := printable("a\x1b[2Kb‮c\r\nd"); got != "a[2Kbc\nd" {
		t.Fatalf("%q", got)
	}
}

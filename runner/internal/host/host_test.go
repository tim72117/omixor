package host

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omixor-core/client"
	"omixor-core/service"

	"omixor-runner/internal/host/hosttest"
	"omixor-runner/internal/runner"
	"omixor-runner/internal/runner/runnertest"
)

func newHost(srv *httptest.Server) *Server {
	cl := client.New(srv.URL)
	cl.Token = func() string { return "tok-123" }
	return &Server{Client: cl, URL: srv.URL, Org: "o1"}
}

func TestHostUsesRESTWithUserToken(t *testing.T) {
	f, srv := hosttest.New(t)
	h := newHost(srv)
	if !h.FeatureEnabled("o1") {
		t.Fatal("功能開著")
	}
	if a := h.Agents("o1"); len(a) != 1 || a[0].ID != "narrator" {
		t.Fatalf("%v", a)
	}
	if q := h.QueuedTasks("o1"); len(q) != 1 || q[0].Status != "queued" {
		t.Fatalf("只列待領取:%v", q)
	}
	res, err := h.Claim("o1", service.ClaimInput{AgentID: "narrator", TaskID: "T-1"}, nil)
	if err != nil || res.Credential.Code != "123456" {
		t.Fatalf("%v %v", res, err)
	}
	if _, err := h.GetTask("o1", "T-1"); err != nil {
		t.Fatal(err)
	}
	st := "inProgress"
	if _, err := h.Report("o1", "T-1", service.TaskReport{Status: &st}); err != nil {
		t.Fatal(err)
	}
	done := "done"
	if _, err := h.WorkerReport("o1", "T-1", "123456", service.TaskReport{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.WorkerReport("o1", "T-1", "000000", service.TaskReport{Status: &done}); service.Code(asServiceError(err)) != 409 {
		t.Fatalf("驗證碼錯要 409:%v", err)
	}
	if toks := f.TokenSet(); len(toks) != 1 || !toks["Bearer tok-123"] {
		t.Fatalf("每個請求都要帶使用者的 token:%v", toks)
	}
	if !strings.HasSuffix(h.AgentEndpoint(), "/mcp/agent") {
		t.Fatal(h.AgentEndpoint())
	}
	h.Endpoint = "https://x/mcp/agent"
	if h.AgentEndpoint() != "https://x/mcp/agent" {
		t.Fatal("要能覆寫")
	}
}

// 被別人領走:領取回 409,runner 靠 service.Code 判斷要跳過
func TestClaimConflictIsCode409(t *testing.T) {
	f, srv := hosttest.New(t)
	f.ClaimErr = 409
	_, err := newHost(srv).Claim("o1", service.ClaimInput{AgentID: "narrator", TaskID: "T-1"}, nil)
	if service.Code(err) != 409 {
		t.Fatalf("要是 409:%v", err)
	}
}

// 功能關閉或清單沒有:不領任務;讀不到也當作關
func TestFeatureDisabledFailsClosed(t *testing.T) {
	f, srv := hosttest.New(t)
	f.Feature = false
	if newHost(srv).FeatureEnabled("o1") {
		t.Fatal("關閉時不能領")
	}
	if (&Server{}).FeatureEnabled("o1") {
		t.Fatal("沒登入當作關")
	}
}

// 沒登入(離線的 config / log):要連網的方法回錯誤,不 panic
func TestOfflineHost(t *testing.T) {
	h := &Server{}
	if _, err := h.Claim("o1", service.ClaimInput{}, nil); err == nil {
		t.Fatal("要回錯誤")
	}
	if h.Agents("o1") != nil || h.QueuedTasks("o1") != nil {
		t.Fatal("離線回空")
	}
}

func TestDirtyFlag(t *testing.T) {
	h := &Server{}
	if h.TakeDirty() {
		t.Fatal("一開始沒變動")
	}
	h.Changed()
	if !h.TakeDirty() || h.TakeDirty() {
		t.Fatal("取走後清掉")
	}
}

// 整條:Runner 用假 server 的 REST 領取、假 claude 執行、以領取驗證碼走 worker/report 回報;設定與日誌寫在本機資料夾
func TestRunnerEndToEndOverREST(t *testing.T) {
	f, srv := hosttest.New(t)
	h := newHost(srv)
	h.Root = t.TempDir()
	fc := &runnertest.Claude{}
	r := runner.New(h, runner.Deps{
		Run:        fc.Run,
		Find:       func() string { return "/fake/bin/claude" },
		AuthStatus: func(context.Context, string) ([]byte, error) { return []byte(`{"loggedIn":true}`), nil },
		Logf:       func(string, ...any) {},
	})
	if _, err := r.SaveConfig("o1", "narrator", runner.Config{AutoRun: true}); err != nil {
		t.Fatal(err)
	}
	if !r.Tick(context.Background(), "o1") {
		t.Fatal("要領取並執行")
	}
	calls := f.CallLog()
	for _, want := range []string{"POST /api/orgs/o1/agent-tasks/claim", "POST /api/orgs/o1/agent-tasks/T-1/worker/report"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("少了 %s:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "/T-1/report") {
		t.Fatalf("有驗證碼時不該退回一般回報:\n%s", calls)
	}
	if strings.Contains(strings.Join(fc.Prompts, ""), fc.Secret) || fc.CfgMode != 0o600 {
		t.Fatal("憑證不能進 prompt、設定檔要 0600")
	}
	if v := r.Status("o1"); len(v.History) != 1 || v.History[0].Outcome != "done" {
		t.Fatalf("%+v", v.History)
	}
	if st, err := os.Stat(filepath.Join(h.Root, "orgs", "o1", "agent-run-logs.json")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("日誌要在本機資料夾且 0600:%v %v", st, err)
	}
}

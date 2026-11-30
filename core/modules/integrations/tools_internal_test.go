package integrations

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// MCP 工具的 I/O(limit、篩選、錯誤句子、機密):直接呼叫工具實作,上游是 github_testenv_test.go 的假 GitHub(從 console 的 tools_github_test.go 搬來的情境)。

func ghToolReq(e *ghEnv, p *model.Principal, args map[string]any) toolReq {
	return toolReq{ctx: context.Background(), p: p, org: ghTestOrg, args: mcp.Args{Raw: args}, rs: &readers{gh: e.r}}
}

func toolJSON(t *testing.T, v any) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(ghJSON(t, v)), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func toolErrText(t *testing.T, v any, err error) string {
	t.Helper()
	if err == nil {
		t.Fatalf("要失敗:%v", v)
	}
	return err.Error()
}

func TestGitHubToolOverviewLimitAndFilter(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	ov := func(args map[string]any) map[string]any {
		v, err := ghOverviewTool(ghToolReq(e, e.member, args))
		if err != nil {
			t.Fatal(err)
		}
		return toolJSON(t, v)
	}
	repo := ov(map[string]any{"refresh": true})["repos"].([]any)[0].(map[string]any)
	if repo["failedRuns"] != 1.0 || len(repo["openPulls"].([]any)) != 1 || len(repo["recentRuns"].([]any)) != 2 {
		t.Fatalf("%v", repo)
	}
	for _, lim := range []any{0, 1, -3} { // 最少 1
		r := ov(map[string]any{"limit": lim})["repos"].([]any)[0].(map[string]any)
		if len(r["recentRuns"].([]any)) != 1 {
			t.Fatalf("limit %v 要 1 筆:%v", lim, r["recentRuns"])
		}
	}
	// 快取共用的內容不被裁掉:再用大的 limit 讀,還是 2 筆
	if r := ov(map[string]any{"limit": 30})["repos"].([]any)[0].(map[string]any); len(r["recentRuns"].([]any)) != 2 {
		t.Fatal("裁切不能動到快取")
	}
	if got := ov(map[string]any{"repo": "https://github.com/" + ghTestRepo})["repos"].([]any); len(got) != 1 {
		t.Fatal("網址寫法也要認得")
	}
	_, err := ghOverviewTool(ghToolReq(e, e.member, map[string]any{"repo": "x"}))
	if msg := toolErrText(t, nil, err); msg != "repo must be written as owner/name" {
		t.Fatal(msg)
	}
}

func TestGitHubToolOverviewLimitCapsThirtyRuns(t *testing.T) {
	e := newGHEnv(t, func(r *http.Request) *http.Response {
		if strings.HasSuffix(r.URL.Path, "/actions/runs") {
			runs := []any{}
			for i := 1; i <= 30; i++ {
				run := ghTestRun7()
				run["id"] = i
				runs = append(runs, run)
			}
			return fakeJSONResp(200, nil, map[string]any{"total_count": 30, "workflow_runs": runs})
		}
		return ghFakeGitHub(r)
	})
	count := func(limit any) int {
		v, err := ghOverviewTool(ghToolReq(e, e.member, map[string]any{"limit": limit}))
		if err != nil {
			t.Fatal(err)
		}
		return len(toolJSON(t, v)["repos"].([]any)[0].(map[string]any)["recentRuns"].([]any))
	}
	if count(nil) != 10 || count(5) != 5 || count(1000) != 30 {
		t.Fatal("預設 10、可調、最多 30")
	}
}

func TestGitHubToolRunsPassesFilters(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	v, err := ghRunsTool(ghToolReq(e, e.member, map[string]any{"status": "failure", "branch": "feat/kids"}))
	if err != nil {
		t.Fatal(err)
	}
	m := toolJSON(t, v)
	if list := m["runs"].([]any); len(list) != 1 || list[0].(map[string]any)["id"] != 7.0 || m["total"] != 132.0 || m["repo"] != ghTestRepo {
		t.Fatalf("%v", m)
	}
	r, _ := e.fake.find("/actions/runs?")
	for _, want := range []string{"per_page=20", "branch=feat%2Fkids", "status=failure"} {
		if !strings.Contains(r.URI, want) {
			t.Fatalf("%s 要含 %s", r.URI, want)
		}
	}
	if _, err := ghRunsTool(ghToolReq(e, e.member, map[string]any{"status": "bogus"})); err == nil || !strings.Contains(err.Error(), "must be one of") {
		t.Fatalf("status 不在清單要擋:%v", err)
	}
	_, err = ghRunsTool(ghToolReq(e, e.member, map[string]any{"repo": "not a repo"}))
	if msg := toolErrText(t, nil, err); msg != "repo must be written as owner/name" {
		t.Fatal(msg)
	}
}

func TestGitHubToolRunLogsAndErrors(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	v, err := ghRunTool(ghToolReq(e, e.member, map[string]any{"id": 7, "log": true, "lines": 5}))
	if err != nil {
		t.Fatal(err)
	}
	m := toolJSON(t, v)
	if fs := m["failedSteps"].([]any); len(fs) != 1 || fs[0] != "test / test › go test ./..." {
		t.Fatalf("%v", m)
	}
	logs := m["logs"].([]any)[0].(map[string]any)
	if tail := logs["tail"].(string); logs["job"] != "test / test" || !strings.HasPrefix(tail, "line 591\n") || !strings.HasSuffix(tail, "line 600") {
		t.Fatalf("log 最少 10 行:%v", logs)
	}
	if s := ghJSON(t, v); strings.Contains(s, ghTestToken) || strings.Contains(s, "SECRETSIG") {
		t.Fatalf("輸出含機密:%s", s)
	}
	if v, _ := ghRunTool(ghToolReq(e, e.member, map[string]any{"id": 7})); toolJSON(t, v)["logs"] != nil {
		t.Fatal("沒要 log 就不附")
	}
	_, err = ghRunTool(ghToolReq(e, e.member, map[string]any{}))
	if msg := toolErrText(t, nil, err); msg != "Missing or invalid integer parameter id" {
		t.Fatal(msg)
	}
	_, err = ghPullTool(ghToolReq(e, e.member, map[string]any{}))
	if msg := toolErrText(t, nil, err); msg != "Missing or invalid integer parameter number" {
		t.Fatal(msg)
	}
	_, err = ghPullTool(ghToolReq(e, e.member, map[string]any{"number": 99}))
	if msg := toolErrText(t, nil, err); !strings.Contains(msg, "not found") || strings.Contains(msg, ghTestToken) {
		t.Fatal(msg)
	}
	pull, err := ghPullTool(ghToolReq(e, e.member, map[string]any{"number": 12}))
	if err != nil {
		t.Fatal(err)
	}
	pm := toolJSON(t, pull)
	if pm["changedFiles"] != 1.0 || pm["files"].([]any)[0].(map[string]any)["filename"] != "web/src/routes.tsx" {
		t.Fatalf("%v", pm)
	}
}

func TestGitHubToolRepoDefaultsAndAccess(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	// 沒給 repo:追蹤兩個以上要列出來;一個都沒有要說明
	*e.repos = []string{ghTestRepo, "a/b"}
	_, err := ghRunsTool(ghToolReq(e, e.member, map[string]any{}))
	if msg := toolErrText(t, nil, err); msg != "Give repo (owner/name); tracked: "+ghTestRepo+", a/b" {
		t.Fatal(msg)
	}
	*e.repos = nil
	_, err = ghRunsTool(ghToolReq(e, e.member, map[string]any{}))
	if msg := toolErrText(t, nil, err); !strings.Contains(msg, "No repo (owner/name) is tracked") {
		t.Fatal(msg)
	}
	// 沒追蹤的 repo 與非成員:403,不連上游
	*e.repos = []string{ghTestRepo}
	before := e.fake.count()
	_, err = ghPullTool(ghToolReq(e, e.member, map[string]any{"repo": "other/repo", "number": 1}))
	if service.Code(err) != 403 {
		t.Fatalf("沒追蹤:%v", err)
	}
	_, err = ghRunsTool(ghToolReq(e, e.other, map[string]any{}))
	if service.Code(err) != 403 {
		t.Fatalf("非成員:%v", err)
	}
	if e.fake.count() != before {
		t.Fatal("不該連上游")
	}
	// 只送 GET
	_, _ = ghRunTool(ghToolReq(e, e.member, map[string]any{"id": 7, "log": true}))
	for _, r := range e.fake.requests() {
		if r.Method != "GET" {
			t.Fatalf("只讀:%s %s", r.Method, r.URI)
		}
	}
}

func TestGitLabToolOverviewLimitedCopy(t *testing.T) {
	ov := GLOverview{
		Projects:  []GLProject{{Key: "a/x"}, {Key: "a/y"}},
		MRs:       []GLMergeRequest{{Project: "a/x", IID: 1}, {Project: "a/y", IID: 2}},
		Pipelines: []GLPipeline{{Project: "a/x", ID: 1}, {Project: "a/x", ID: 2}, {Project: "a/y", ID: 3}},
		Errors:    map[string]string{"a/y": "boom"},
	}
	all := glLimited(ov, "", 1)
	if len(all.Pipelines) != 2 || len(all.MRs) != 2 || len(all.Projects) != 2 {
		t.Fatalf("每個專案最多 1 筆 pipeline:%+v", all)
	}
	one := glLimited(ov, "A/X", 10)
	if len(one.Projects) != 1 || len(one.MRs) != 1 || len(one.Pipelines) != 2 || len(one.Errors) != 0 {
		t.Fatalf("只留 a/x:%+v", one)
	}
	if len(ov.Pipelines) != 3 || len(ov.Errors) != 1 {
		t.Fatal("原本(快取)的內容不能被改")
	}
}

func TestToolsLocalOfRejectsRemoteAndAgent(t *testing.T) {
	called := false
	fn := bindTool(func(toolReq) (any, error) { called = true; return nil, nil })
	for name, c := range map[string]struct {
		bk   backend.Backend
		code int
		msg  string
	}{
		"remote":  {&backend.Remote{}, 501, "not available through this connection"},
		"nil":     {nil, 501, "not available through this connection"},
		"agent":   {&backend.Local{Svc: &service.Service{}, P: &model.Principal{Agent: &model.AgentIdentity{}}}, 403, "Agent credentials cannot use this tool"},
		"no user": {&backend.Local{Svc: &service.Service{}}, 501, "not available through this connection"},
	} {
		_, err := fn(module.ToolCall{Org: "o1", Backend: c.bk})
		if err == nil || service.Code(err) != c.code || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s:%v", name, err)
		}
	}
	if called {
		t.Fatal("被擋的呼叫不能執行工具")
	}
}

func TestModuleToolsTableIsReadOnlyAndGated(t *testing.T) {
	seen := map[string]bool{}
	for _, tl := range moduleTools() {
		if !tl.ReadOnly || tl.Feature == "" || tl.Fn == nil || seen[tl.Name] {
			t.Errorf("%s:唯讀、有功能、有實作、不重名", tl.Name)
		}
		seen[tl.Name] = true
		if _, ok := model.FeatureByKey(tl.Feature); !ok {
			t.Errorf("%s 的功能 %s 沒登記", tl.Name, tl.Feature)
		}
		if tl.Schema["type"] != "object" || tl.Schema["additionalProperties"] != false {
			t.Errorf("%s 的 schema", tl.Name)
		}
	}
}

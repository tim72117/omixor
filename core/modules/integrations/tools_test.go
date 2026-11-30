package integrations_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"unicode"

	"omixor-core/backend"
	"omixor-core/client"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/service"
)

// MCP 工具(github*、gitlab*、gcp*)經過真的 MCP 端點(管理端點、統一入口、角色端點)與真的模組接線,上游是 e2e_test.go 的假 GitHub、GitLab、Google。
// 各工具的參數與輸出細節(limit、篩選、錯誤句子)在 tools_internal_test.go。

// 工具清單(釘住:新增、改名、換功能或取消唯讀都要明確改這裡)
var toolPins = []struct{ name, feature, required string }{
	{"github", "development.repos", ""},
	{"github_runs", "development.repos", ""},
	{"github_run", "development.repos", "id"},
	{"github_pull", "development.repos", "number"},
	{"gitlab", "development.repos", ""},
	{"gitlab_jobs", "development.repos", "pipeline"},
	{"gitlab_job_log", "development.repos", "job"},
	{"gitlab_mr", "development.repos", "iid"},
	{"gcp", "infrastructure.gcp", ""},
	{"gcp_logs", "infrastructure.gcp", ""},
	{"gcp_metrics", "infrastructure.gcp", ""},
}

func pinnedNames() []string {
	var out []string
	for _, p := range toolPins {
		out = append(out, p.name)
	}
	return out
}

// ---- MCP 端點的測試輔助 ----

func (x *e2e) principal(c *client.Client) *model.Principal {
	x.t.Helper()
	p, err := x.svc.Authenticate(c.Token())
	if err != nil {
		x.t.Fatal(err)
	}
	return p
}

// readOnlyOf OAuth 唯讀授權(mcp:read)的身分
func readOnlyOf(p *model.Principal) *model.Principal {
	q := *p
	q.ReadOnly, q.Via = true, model.ViaOAuth
	return &q
}

func (x *e2e) unified(p *model.Principal) http.Handler {
	return mcp.UnifiedEndpoint(mcp.UnifiedEndpointConfig{Resolve: func(*http.Request) (backend.Backend, error) {
		return &backend.Local{Svc: x.svc, P: p}, nil
	}})
}

func (x *e2e) admin(p *model.Principal, org string) http.Handler {
	return mcp.AdminEndpoint(mcp.AdminEndpointConfig{Resolve: func(*http.Request) (backend.Backend, string, error) {
		return &backend.Local{Svc: x.svc, P: p}, org, nil
	}})
}

func rpc(t *testing.T, h http.Handler, auth string, body map[string]any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("HTTP %d %s", w.Code, w.Body.String())
	}
	return m
}

func listTools(t *testing.T, h http.Handler, auth string) map[string]map[string]any {
	t.Helper()
	m := rpc(t, h, auth, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	res, _ := m["result"].(map[string]any)
	if res == nil {
		t.Fatalf("tools/list:%v", m)
	}
	out := map[string]map[string]any{}
	for _, d := range res["tools"].([]any) {
		d := d.(map[string]any)
		out[d["name"].(string)] = d
	}
	return out
}

// callTool 呼叫工具;回傳是否為工具錯誤與全部文字(JSON-RPC 層的錯誤,例如沒有這個工具,也算錯誤、文字是 message)
func callTool(t *testing.T, h http.Handler, auth, name string, args map[string]any) (bool, string) {
	t.Helper()
	m := rpc(t, h, auth, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	if e, ok := m["error"].(map[string]any); ok {
		return true, e["message"].(string)
	}
	res := m["result"].(map[string]any)
	var texts []string
	for _, c := range res["content"].([]any) {
		texts = append(texts, c.(map[string]any)["text"].(string))
	}
	isErr, _ := res["isError"].(bool)
	return isErr, strings.Join(texts, "\n")
}

func callOK(t *testing.T, h http.Handler, name string, args map[string]any, notIn ...string) map[string]any {
	t.Helper()
	isErr, out := callTool(t, h, "", name, args)
	if isErr {
		t.Fatalf("%s:%s", name, out)
	}
	for _, s := range notIn {
		if strings.Contains(out, s) {
			t.Fatalf("%s 的輸出含有機密 %q:%s", name, s, out)
		}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("%s 的輸出不是 JSON 物件:%s", name, out)
	}
	return m
}

func callErr(t *testing.T, h http.Handler, name string, args map[string]any) string {
	t.Helper()
	isErr, out := callTool(t, h, "", name, args)
	if !isErr {
		t.Fatalf("%s 要失敗:%s", name, out)
	}
	return out
}

// setupAll 組織 o1 設好三個平台:GitHub(acme/web)、GitLab(web/shop)、GCP(proj-one、服務 api;ADC)
func (x *e2e) setupAll() {
	x.t.Helper()
	for path, body := range map[string]string{
		"github":       `{"repos":["acme/web"]}`,
		"gitlab":       `{"baseUrl":"https://` + e2eGitHost + `","projects":["web/shop"]}`,
		"gcp/settings": `{"project":"proj-one","region":"asia-east1","services":["api"]}`,
	} {
		code, out := x.post(x.boss, o1+path, body)
		x.want(200, code, out, "設定 "+path)
	}
	x.saveCredential("github", `{"token":"`+e2eGitHubToken+`"}`, "octo")
	x.saveCredential("gitlab", `{"token":"`+e2eGitLabToken+`"}`, "user #5")
}

func hasCJK(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		return unicode.Is(unicode.Han, r) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF)
	}) >= 0
}

func walkCJK(path string, v any, t *testing.T) {
	switch x := v.(type) {
	case string:
		if hasCJK(x) {
			t.Errorf("給 LLM 看的規格要英文:%s = %s", path, x)
		}
	case []any:
		for i, e := range x {
			walkCJK(path, e, t)
			_ = i
		}
	case map[string]any:
		for k, e := range x {
			walkCJK(path+"."+k, e, t)
		}
	}
}

// ---- 清單 ----

func TestToolsListedForUserTokenOnBothEndpoints(t *testing.T) {
	x := newE2E(t)
	p := x.principal(x.alice)
	for name, h := range map[string]http.Handler{"統一入口": x.unified(p), "管理端點": x.admin(p, "o1")} {
		tools := listTools(t, h, "")
		for _, pin := range toolPins {
			d := tools[pin.name]
			if d == nil {
				t.Fatalf("%s:沒有列出 %s", name, pin.name)
			}
			if d["annotations"].(map[string]any)["readOnlyHint"] != true {
				t.Errorf("%s:%s 要標唯讀", name, pin.name)
			}
			walkCJK(pin.name, d, t)
			req, _ := d["inputSchema"].(map[string]any)["required"].([]any)
			wantReq := []any{}
			if pin.name != "" && pin.required != "" {
				wantReq = append(wantReq, pin.required)
			}
			if name == "管理端點" && !slices.Equal(req, wantReq) {
				t.Errorf("%s 的必填參數:%v,要 %v", pin.name, req, wantReq)
			}
		}
	}
}

// 工具與功能的對照也釘住:model.Features 有這兩個功能(gcp 用核心已有的 infrastructure.gcp,不新增)
func TestToolsFeaturePinned(t *testing.T) {
	for _, pin := range toolPins {
		if _, ok := model.FeatureByKey(pin.feature); !ok {
			t.Errorf("%s 的功能 %s 沒登記", pin.name, pin.feature)
		}
	}
	if got := len(toolPins); got != 11 {
		t.Fatal(got)
	}
}

func TestToolsVisibleToReadOnlyOAuth(t *testing.T) {
	x := newE2E(t)
	x.setupAll()
	ro := readOnlyOf(x.principal(x.alice))
	for name, h := range map[string]http.Handler{"統一入口": x.unified(ro), "管理端點": x.admin(ro, "o1")} {
		tools := listTools(t, h, "")
		for _, n := range pinnedNames() {
			if tools[n] == nil {
				t.Errorf("%s:唯讀授權要看得到 %s", name, n)
			}
		}
		args := map[string]any{"org": "o1"}
		if name == "管理端點" {
			args = map[string]any{}
		}
		callOK(t, h, "github", args, e2eGitHubToken)
		callOK(t, h, "gitlab", args, e2eGitLabToken)
	}
}

// 讀寫(mcp:write)的 OAuth 一樣可以用(都是唯讀工具);角色端點不掛模組工具,列不到、呼叫不到
func TestToolsAbsentFromAgentEndpoint(t *testing.T) {
	x := newE2E(t)
	x.setupAll()
	h := mcp.AgentEndpoint(mcp.AgentEndpointConfig{Svc: x.svc})
	tools := listTools(t, h, "Bearer "+x.agentAuth)
	for _, n := range pinnedNames() {
		if tools[n] != nil {
			t.Errorf("角色端點不該列出 %s", n)
		}
		if isErr, out := callTool(t, h, "Bearer "+x.agentAuth, n, map[string]any{}); !isErr || strings.Contains(out, "acme/web") {
			t.Errorf("角色端點呼叫 %s 要失敗:%s", n, out)
		}
	}
}

// ---- 呼叫:資料來自假上游、機密不外洩 ----

func TestToolsGitHubViaMCP(t *testing.T) {
	x := newE2E(t)
	x.setupAll()
	h := x.unified(x.principal(x.alice))
	secrets := []string{e2eGitHubToken, "SECRETSIG"}
	org := func(m map[string]any) map[string]any { m["org"] = "o1"; return m }

	ov := callOK(t, h, "github", org(map[string]any{"repo": "acme/web", "limit": 5}), secrets...)
	if repos := ov["repos"].([]any); len(repos) != 1 || repos[0].(map[string]any)["repo"] != "acme/web" {
		t.Fatalf("概況:%v", ov)
	}
	runs := callOK(t, h, "github_runs", org(map[string]any{"status": "failure"}), secrets...) // 只追蹤一個 repo:repo 可省略
	if list := runs["runs"].([]any); runs["repo"] != "acme/web" || len(list) != 1 || list[0].(map[string]any)["id"] != 7.0 {
		t.Fatalf("執行紀錄:%v", runs)
	}
	run := callOK(t, h, "github_run", org(map[string]any{"id": 7, "log": true, "lines": 20}), secrets...)
	if fs, _ := run["failedSteps"].([]any); fs == nil {
		t.Fatalf("要有 failedSteps:%v", run)
	}
	logs := run["logs"].([]any)[0].(map[string]any)
	tail := logs["tail"].(string)
	if logs["job"] != "test" || !strings.Contains(tail, e2eSHA) || !strings.Contains(tail, "last line") || strings.Contains(tail, "Zq9Xk2LmN8pR4tVw7yBc") {
		t.Fatalf("log 要保留 git id、遮掉機密:%v", logs)
	}
	pull := callOK(t, h, "github_pull", org(map[string]any{"number": 12}), secrets...)
	if pull["pull"].(map[string]any)["number"] != 12.0 {
		t.Fatalf("PR:%v", pull)
	}
	if x.net.sawAuth("pipelines.actions.githubusercontent.com", "Bearer") {
		t.Fatal("憑證不能送到 log 主機")
	}
}

func TestToolsGitLabViaMCP(t *testing.T) {
	x := newE2E(t)
	x.setupAll()
	h := x.unified(x.principal(x.alice))
	secrets := []string{e2eGitLabToken}
	org := func(m map[string]any) map[string]any { m["org"] = "o1"; return m }

	ov := callOK(t, h, "gitlab", org(map[string]any{"project": "web/shop", "limit": 1}), secrets...)
	if len(ov["pipelines"].([]any)) != 1 || len(ov["mrs"].([]any)) != 1 {
		t.Fatalf("概況:%v", ov)
	}
	jobs := callOK(t, h, "gitlab_jobs", org(map[string]any{"pipeline": 501}), secrets...)
	if len(jobs["jobs"].([]any)) != 1 {
		t.Fatalf("jobs:%v", jobs)
	}
	log := callOK(t, h, "gitlab_job_log", org(map[string]any{"job": 901, "lines": 50}), secrets...)
	if tail := log["tail"].(string); !strings.Contains(tail, e2eSHA) || !strings.Contains(tail, "FAIL") {
		t.Fatalf("紀錄要保留 git id:%v", log)
	}
	mr := callOK(t, h, "gitlab_mr", org(map[string]any{"iid": 1}), secrets...)
	if mr["mr"].(map[string]any)["iid"] != 1.0 {
		t.Fatalf("MR:%v", mr)
	}
}

func TestToolsGCPViaMCP(t *testing.T) {
	x := newE2E(t)
	x.setupAll()
	g := x.net.google
	secrets := []string{g.SAJSON(t), "PRIVATE KEY", g.URL(), "ya29"}
	secrets = append(secrets, "adc-token")
	h := x.admin(x.principal(x.alice), "o1")

	ov := callOK(t, h, "gcp", map[string]any{"service": "api"}, secrets...)
	if ov["project"] != "proj-one" || ov["region"] != "asia-east1" || ov["services"] == nil {
		t.Fatalf("概況:%v", ov)
	}
	if _, ok := ov["revisions"]; !ok {
		t.Fatalf("給 service 要附版本:%v", ov)
	}
	logs := callOK(t, h, "gcp_logs", map[string]any{"service": "api", "limit": 5}, secrets...)
	if logs["severity"] != "ERROR" || logs["hours"] != 24.0 || logs["count"] == nil || logs["entries"] == nil {
		t.Fatalf("日誌:%v", logs)
	}
	if msg := callErr(t, h, "gcp_logs", map[string]any{}); !strings.Contains(msg, "exactly one of service or job") {
		t.Fatal(msg)
	}
	m := callOK(t, h, "gcp_metrics", map[string]any{}, secrets...) // 只追蹤一個服務:service 可省略
	if m["service"] != "api" || m["totals"] == nil || m["hours"] != 24.0 {
		t.Fatalf("指標:%v", m)
	}
}

// ---- 擋掉的情況 ----

func TestToolsRejectNonMemberAndUntracked(t *testing.T) {
	x := newE2E(t)
	x.setupAll()
	carol := x.principal(x.carol) // 只在 o2,不是 o1 的成員
	for name, h := range map[string]http.Handler{"統一入口": x.unified(carol), "管理端點": x.admin(carol, "o1")} {
		before := len(x.net.hosts)
		for _, n := range pinnedNames() {
			args := map[string]any{"org": "o1", "id": 7, "number": 12, "pipeline": 501, "job": 901, "iid": 1, "service": "api", "repo": "acme/web", "project": "web/shop"}
			isErr, out := callTool(t, h, "", n, args)
			if !isErr || strings.Contains(out, "acme/web\"") {
				t.Errorf("%s:非成員呼叫 %s 要失敗:%s", name, n, out)
			}
		}
		if len(x.net.hosts) != before {
			t.Fatalf("%s:非成員不該連到任何上游", name)
		}
	}

	// 成員讀沒追蹤的 repo、專案、服務:拒絕,而且不連上游
	h := x.unified(x.principal(x.alice))
	before := len(x.net.hosts)
	for n, args := range map[string]map[string]any{
		"github":         {"repo": "other/repo"},
		"github_runs":    {"repo": "other/repo"},
		"github_run":     {"repo": "other/repo", "id": 7},
		"github_pull":    {"repo": "other/repo", "number": 1},
		"gitlab":         {"project": "web/other"},
		"gitlab_jobs":    {"project": "web/other", "pipeline": 501},
		"gitlab_job_log": {"project": "web/other", "job": 901},
		"gitlab_mr":      {"project": "web/other", "iid": 1},
		"gcp_logs":       {"service": "ghost"},
		"gcp_metrics":    {"service": "ghost"},
	} {
		args["org"] = "o1"
		if out := callErr(t, h, n, args); !strings.Contains(out, "not tracked") {
			t.Errorf("%s:沒追蹤的要拒絕並說明:%s", n, out)
		}
	}
	for _, host := range x.net.hosts[before:] {
		if host != "oauth2.googleapis.com" && !strings.HasSuffix(host, ".googleapis.com") && host != "metadata.google.internal" {
			t.Fatalf("沒追蹤的專案或 repo 不該連到 %s", host)
		}
	}
}

func TestToolsFeatureOffRejected(t *testing.T) {
	x := newE2E(t)
	x.setupAll()
	h := x.unified(x.principal(x.alice))
	args := map[string]any{"org": "o1"}
	callOK(t, h, "github", args)
	callOK(t, h, "gcp", args)
	if _, err := x.svc.SaveSystemSettings(x.principal(x.boss), "o1", service.SystemSettingsInput{Features: map[string]bool{"development.repos": false}}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"github", "gitlab"} {
		if out := callErr(t, h, n, args); !strings.Contains(out, "development.repos feature is turned off") {
			t.Fatalf("%s:%s", n, out)
		}
	}
	callOK(t, h, "gcp", args) // 只關 development.repos:gcp 不受影響
	if _, err := x.svc.SaveSystemSettings(x.principal(x.boss), "o1", service.SystemSettingsInput{Features: map[string]bool{"infrastructure.gcp": false}}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"gcp", "gcp_logs", "gcp_metrics"} {
		if out := callErr(t, h, n, map[string]any{"org": "o1", "service": "api"}); !strings.Contains(out, "infrastructure.gcp feature is turned off") {
			t.Fatalf("%s:%s", n, out)
		}
	}
}

// 沒設定、沒憑證:要回說明(不是 500),告訴呼叫者下一步
func TestToolsNotConfiguredExplain(t *testing.T) {
	x := newE2E(t)
	h := x.unified(x.principal(x.alice))
	for _, n := range []string{"github", "gitlab"} {
		out := callErr(t, h, n, map[string]any{"org": "o1"})
		if out == "" || strings.Contains(out, "panic") {
			t.Fatalf("%s:%q", n, out)
		}
	}
	if out := callErr(t, h, "gcp", map[string]any{"org": "o1"}); !strings.Contains(out, "not configured") {
		t.Fatal(out)
	}
}

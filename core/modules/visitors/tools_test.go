package visitors_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"

	"omixor-core/backend"
	"omixor-core/client"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/service"
)

// MCP 工具 site_visitors 經過真的 MCP 端點(管理端點、統一入口、角色端點)與真的模組接線,上游是 helpers_test.go 的假網站後台。

func (e *env) principal(c *client.Client) *model.Principal {
	e.t.Helper()
	p, err := e.svc.Authenticate(c.Token())
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) unified(p *model.Principal) http.Handler {
	return mcp.UnifiedEndpoint(mcp.UnifiedEndpointConfig{Resolve: func(*http.Request) (backend.Backend, error) {
		return &backend.Local{Svc: e.svc, P: p}, nil
	}})
}

func (e *env) admin(p *model.Principal, org string) http.Handler {
	return mcp.AdminEndpoint(mcp.AdminEndpointConfig{Resolve: func(*http.Request) (backend.Backend, string, error) {
		return &backend.Local{Svc: e.svc, P: p}, org, nil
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

// callTool 呼叫工具;回傳是否為工具錯誤與全部文字
func callTool(t *testing.T, h http.Handler, auth string, args map[string]any) (bool, string) {
	t.Helper()
	m := rpc(t, h, auth, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "site_visitors", "arguments": args}})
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

func callOK(t *testing.T, h http.Handler, args map[string]any) map[string]any {
	t.Helper()
	isErr, out := callTool(t, h, "", args)
	if isErr {
		t.Fatalf("site_visitors:%s", out)
	}
	if strings.Contains(out, siteToken) {
		t.Fatalf("輸出含有機密:%s", out)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("輸出不是 JSON 物件:%s", out)
	}
	return m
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
		for _, e := range x {
			walkCJK(path, e, t)
		}
	case map[string]any:
		for k, e := range x {
			walkCJK(path+"."+k, e, t)
		}
	}
}

func readOnlyOf(p *model.Principal) *model.Principal {
	q := *p
	q.ReadOnly, q.Via = true, model.ViaOAuth
	return &q
}

func TestToolListedReadOnlyEnglish(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	e.setup(boss)
	for name, h := range map[string]http.Handler{
		"統一入口": e.unified(e.principal(alice)), "管理端點": e.admin(e.principal(alice), "o1"),
		"OAuth 唯讀(統一入口)": e.unified(readOnlyOf(e.principal(alice))), "OAuth 唯讀(管理端點)": e.admin(readOnlyOf(e.principal(alice)), "o1"),
	} {
		d := listTools(t, h, "")["site_visitors"]
		if d == nil {
			t.Fatalf("%s:沒有列出 site_visitors", name)
		}
		if d["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Errorf("%s:要標唯讀", name)
		}
		walkCJK("site_visitors", d, t)
		req, _ := d["inputSchema"].(map[string]any)["required"].([]any)
		if strings.Contains(name, "管理端點") && len(req) != 0 { // 統一入口多一個 org 參數
			t.Errorf("%s:沒有必填參數:%v", name, req)
		}
	}
	// 工具屬於 monitoring.visitors
	if _, ok := model.FeatureByKey("monitoring.visitors"); !ok {
		t.Fatal("功能沒登記")
	}
}

func TestToolAbsentFromAgentEndpoint(t *testing.T) {
	e, boss, _ := newEnv(t, true)
	e.setup(boss)
	cl := func() string {
		if _, err := boss.SaveAgent("o1", model.Agent{ID: "cto", Name: "cto", Active: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := boss.AssignTask("o1", service.TaskInput{AgentID: "cto", Title: "t"}); err != nil {
			t.Fatal(err)
		}
		c, err := boss.ClaimTask("o1", service.ClaimInput{AgentID: "cto"})
		if err != nil || c.Credential == nil {
			t.Fatal(c, err)
		}
		return "Bearer cto:" + c.Credential.Secret
	}()
	h := mcp.AgentEndpoint(mcp.AgentEndpointConfig{Svc: e.svc})
	if listTools(t, h, cl)["site_visitors"] != nil {
		t.Error("角色端點不該列出 site_visitors")
	}
	if isErr, out := callTool(t, h, cl, map[string]any{}); !isErr || strings.Contains(out, "users") {
		t.Errorf("角色端點呼叫要失敗:%s", out)
	}
	// 角色身分透過模組層(例如誤接)也不能用:REST 路由只收人的 token
	if code, _ := e.call(strings.TrimPrefix(cl, "Bearer "), "GET", o1+"overview", ""); code != 401 && code != 403 {
		t.Errorf("角色憑證讀 REST:%d", code)
	}
}

func TestToolReadsOverview(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	e.setup(boss)
	h := e.unified(e.principal(alice))
	args := func(m map[string]any) map[string]any { m["org"] = "o1"; return m }

	out := callOK(t, h, args(map[string]any{"range": "7d"}))
	if q := e.site.lastQuery(); q != "/api/admin/overview?range=7d" {
		t.Fatalf("送給網站的:%s", q)
	}
	if out["funnel"].(map[string]any)["played"] != 42.0 || out["range"] != "7d" || out["users"] != 12.0 {
		t.Fatalf("%v", out)
	}
	var ls []string
	for _, l := range out["lessons"].([]any) {
		ls = append(ls, l.(map[string]any)["lesson"].(string))
	}
	if strings.Join(ls, ",") != "l0/0.0,l0/0.1" {
		t.Fatal("只列有紀錄的有播放器的課,依打開次數排序:", ls)
	}
	if g := out["gates"].([]any)[0].(map[string]any); g["views"] != 5.0 || g["path"] != "/courses/tools/0" {
		t.Fatal(g)
	}
	gs := out["guestStats"].(map[string]any)
	if gs["homeStaysTotal"] != 1.0 || gs["idleVisitsTotal"] != 1.0 || gs["idleVisits"].([]any)[0].(map[string]any)["openedAt"] != "2026-11-10T08:00:00Z" {
		t.Fatalf("%v", gs)
	}
	if all := callOK(t, h, args(map[string]any{"range": "all"})); all["range"] != "all" {
		t.Fatal(all["range"])
	}
	if def := callOK(t, h, args(map[string]any{})); def["range"] != "1d" {
		t.Fatal(def["range"])
	}
	// 管理端點(組織取自路徑)
	callOK(t, e.admin(e.principal(alice), "o1"), map[string]any{})

	// 壞範圍:英文錯誤,不連網站
	n := e.site.hitCount()
	if isErr, msg := callTool(t, h, "", args(map[string]any{"range": "2y"})); !isErr || !strings.Contains(msg, "range must be one of all, 30m, 12h, 1d, 7d") {
		t.Fatalf("壞範圍:%v %s", isErr, msg)
	}
	if e.site.hitCount() != n {
		t.Fatal("壞範圍不該連網站")
	}
	// 輸出的清單有上限(其餘只給總數)
	var stays []map[string]any
	for i := 0; i < 30; i++ {
		stays = append(stays, map[string]any{"guest": "g", "visits": 1})
	}
	b, _ := json.Marshal(map[string]any{"users": 1, "guestStats": map[string]any{"homeStays": stays}})
	e.advance(61e9)
	e.site.set(200, nil, string(b))
	big := callOK(t, h, args(map[string]any{}))
	if gs := big["guestStats"].(map[string]any); len(gs["homeStays"].([]any)) != 20 || gs["homeStaysTotal"] != 30.0 {
		t.Fatalf("清單上限:%v", gs["homeStaysTotal"])
	}
}

func TestToolFeatureGateAndErrors(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	h := e.unified(e.principal(alice))
	args := map[string]any{"org": "o1"}

	// 沒設網址:英文的 409 說明
	if isErr, msg := callTool(t, h, "", args); !isErr || !strings.Contains(msg, "not configured") || hasCJK(msg) {
		t.Fatalf("沒設定:%v %s", isErr, msg)
	}
	e.setup(boss)
	callOK(t, h, args)

	// 組織關掉功能:拒絕(工具還列得出來,呼叫時擋)
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"monitoring.visitors": false}}); err != nil {
		t.Fatal(err)
	}
	n := e.site.hitCount()
	if isErr, msg := callTool(t, h, "", args); !isErr || !strings.Contains(msg, "monitoring.visitors") || e.site.hitCount() != n {
		t.Fatalf("功能關掉:%v %s", isErr, msg)
	}
	// 非成員:403
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"monitoring.visitors": true}}); err != nil {
		t.Fatal(err)
	}
	carol := e.principal(e.login("evo-carol"))
	if isErr, msg := callTool(t, e.unified(carol), "", args); !isErr || e.site.hitCount() != n {
		t.Fatalf("非成員:%v %s", isErr, msg)
	}
	// 上游出錯且舊資料太舊(超過一天):英文錯誤,不含上游內容與 token
	e.advance(25 * 3600e9)
	e.site.set(500, nil, `{"error":"SECRETDETAIL `+siteToken+`"}`)
	isErr, msg := callTool(t, h, "", args)
	if !isErr || strings.Contains(msg, "SECRETDETAIL") || strings.Contains(msg, siteToken) || hasCJK(msg) {
		t.Fatalf("上游出錯:%v %s", isErr, msg)
	}
}

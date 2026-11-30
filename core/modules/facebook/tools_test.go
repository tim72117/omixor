package facebook_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/service"
)

// MCP 工具經過真的 MCP 端點(管理端點、統一入口、角色端點)與真的模組接線,上游是 helpers_test.go 的假 Graph。

var readTools = []string{"fb_pages", "fb_posts", "fb_insights", "fb_drafts"}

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

func callOK(t *testing.T, h http.Handler, name string, args map[string]any) map[string]any {
	t.Helper()
	isErr, out := callTool(t, h, "", name, args)
	if isErr {
		t.Fatalf("%s:%s", name, out)
	}
	noSecrets(t, name, out)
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

func oauthWriteOf(p *model.Principal) *model.Principal {
	q := *p
	q.ReadOnly, q.Via = false, model.ViaOAuth
	return &q
}

func TestToolsListedAndEnglish(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	ap := e.principal(alice)
	for name, h := range map[string]http.Handler{"統一入口": e.unified(ap), "管理端點": e.admin(ap, "o1")} {
		tools := listTools(t, h, "")
		for _, n := range readTools {
			d := tools[n]
			if d == nil {
				t.Fatalf("%s:沒有列出 %s", name, n)
			}
			if d["annotations"].(map[string]any)["readOnlyHint"] != true {
				t.Errorf("%s:%s 要標唯讀", name, n)
			}
			walkCJK(n, d, t)
		}
		save := tools["fb_draft_save"]
		if save == nil || save["annotations"].(map[string]any)["readOnlyHint"] == true {
			t.Fatalf("%s:fb_draft_save 要列出且不是唯讀:%v", name, save)
		}
		walkCJK("fb_draft_save", save, t)
		// 沒有任何發佈、排程、取消排程的工具
		for n := range tools {
			if strings.HasPrefix(n, "fb_") && !contains(append(readTools, "fb_draft_save"), n) {
				t.Errorf("%s:不該有這個 fb 工具:%s", name, n)
			}
			if strings.Contains(n, "publish") || strings.Contains(n, "schedule") {
				t.Errorf("%s:不該有發佈類工具:%s", name, n)
			}
		}
		if !strings.Contains(save["description"].(string), "never publishes") {
			t.Error("說明要講清楚只存草稿")
		}
	}
	if _, ok := model.FeatureByKey("automation.facebook"); !ok {
		t.Fatal("功能沒登記")
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// OAuth 唯讀只看得到四個讀取工具;OAuth 寫入(受限寫入)與角色端點看不到 fb_draft_save,也呼叫不到;更沒有發佈工具可叫
func TestDraftSaveNotForOAuthOrAgents(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	ap := e.principal(alice)
	args := map[string]any{"org": "o1", "message": "from oauth"}

	ro := e.unified(readOnlyOf(ap))
	tools := listTools(t, ro, "")
	for _, n := range readTools {
		if tools[n] == nil {
			t.Errorf("OAuth 唯讀要看得到 %s", n)
		}
	}
	if tools["fb_draft_save"] != nil {
		t.Error("OAuth 唯讀不該看到 fb_draft_save")
	}
	if isErr, out := callTool(t, ro, "", "fb_draft_save", args); !isErr {
		t.Errorf("OAuth 唯讀呼叫 fb_draft_save 要失敗:%s", out)
	}
	wr := e.unified(oauthWriteOf(ap))
	if listTools(t, wr, "")["fb_draft_save"] != nil {
		t.Error("OAuth 寫入不該看到 fb_draft_save(不在 OAuth 寫入白名單)")
	}
	if isErr, out := callTool(t, wr, "", "fb_draft_save", args); !isErr {
		t.Errorf("OAuth 寫入呼叫 fb_draft_save 要失敗:%s", out)
	}
	if isErr, out := callTool(t, e.unified(ap), "", "fb_publish", map[string]any{"org": "o1", "id": "x"}); !isErr {
		t.Errorf("沒有發佈工具:%s", out)
	}
	// 草稿一份都沒存成
	if l := getOK(t, e, alice, "drafts"); l["total"] != 0.0 {
		t.Fatalf("%v", l)
	}

	// 角色端點:不掛模組工具
	cred := "Bearer " + e.agentCredential(boss)
	h := mcp.AgentEndpoint(mcp.AgentEndpointConfig{Svc: e.svc})
	for n := range listTools(t, h, cred) {
		if strings.HasPrefix(n, "fb_") {
			t.Errorf("角色端點不該列出 %s", n)
		}
	}
	for _, n := range append(readTools, "fb_draft_save") {
		if isErr, _ := callTool(t, h, cred, n, map[string]any{"message": "x"}); !isErr {
			t.Errorf("角色端點呼叫 %s 要失敗", n)
		}
	}
	if l := getOK(t, e, alice, "drafts"); l["total"] != 0.0 {
		t.Fatalf("角色不能存草稿:%v", l)
	}
}

func TestReadTools(t *testing.T) {
	e, boss, alice := newEnv(t)
	h := e.unified(e.principal(alice))
	args := func(m map[string]any) map[string]any { m["org"] = "o1"; return m }

	// 沒設憑證:英文 409 說明
	if isErr, msg := callTool(t, h, "", "fb_pages", args(map[string]any{})); !isErr || !strings.Contains(msg, "not connected") || hasCJK(msg) {
		t.Fatalf("沒設定:%v %s", isErr, msg)
	}
	e.setup(boss)

	pages := callOK(t, h, "fb_pages", args(map[string]any{}))
	if pages["connected"] != true || len(list(t, pages["pages"])) != 2 {
		t.Fatalf("%v", pages)
	}
	posts := callOK(t, h, "fb_posts", args(map[string]any{"page": pageA, "limit": 3}))
	pg := list(t, posts["pages"])[0].(map[string]any)
	if len(list(t, pg["posts"])) != 2 || len(list(t, pg["scheduled"])) != 2 || len(list(t, list(t, pg["posts"])[0].(map[string]any)["insights"])) != 3 {
		t.Fatalf("預設含排程與成效:%v", pg)
	}
	noSched := callOK(t, h, "fb_posts", args(map[string]any{"page": pageA, "scheduled": false, "insights": false}))
	if pg = list(t, noSched["pages"])[0].(map[string]any); len(list(t, pg["scheduled"])) != 0 || len(list(t, list(t, pg["posts"])[0].(map[string]any)["insights"])) != 0 {
		t.Fatalf("%v", pg)
	}
	ins := callOK(t, h, "fb_insights", args(map[string]any{"page": "Page 111", "period": "week", "days": 7}))
	if im := list(t, list(t, ins["pages"])[0].(map[string]any)["metrics"]); len(im) != 5 {
		t.Fatalf("%v", ins)
	}
	if isErr, msg := callTool(t, h, "", "fb_insights", args(map[string]any{"period": "hour"})); !isErr || !strings.Contains(msg, "period must be one of day, week, days_28") {
		t.Fatalf("壞 period:%v %s", isErr, msg)
	}
	if isErr, msg := callTool(t, h, "", "fb_posts", args(map[string]any{"page": "nope"})); !isErr || !strings.Contains(msg, "not found") || hasCJK(msg) {
		t.Fatalf("找不到專頁:%v %s", isErr, msg)
	}
	// 管理端點(組織取自路徑)
	callOK(t, e.admin(e.principal(alice), "o1"), "fb_pages", map[string]any{})
	// 上游出錯:英文錯誤,不含權杖
	e.advance(25 * 3600e9)
	e.fg.set(500, nil, `{"error":{"message":"SECRET `+tokA+`","code":2}}`)
	isErr, msg := callTool(t, h, "", "fb_pages", args(map[string]any{}))
	if !isErr || strings.Contains(msg, tokA) || hasCJK(msg) {
		t.Fatalf("上游出錯:%v %s", isErr, msg)
	}
}

func TestDraftTools(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	h := e.unified(e.principal(alice))
	args := func(m map[string]any) map[string]any { m["org"] = "o1"; return m }

	d := callOK(t, h, "fb_draft_save", args(map[string]any{"message": "  keep spaces  ", "link": "https://example.com/a", "proposed_time": "2026-11-20T20:00:00+08:00", "source": "task:T-5"}))
	if d["state"] != "draft" || d["message"] != "  keep spaces  " || d["pageId"] != pageA || d["scheduledAt"] != "2026-11-20T12:00:00Z" || d["source"] != "task:T-5" ||
		!strings.Contains(d["createdBy"].(string), "alice") || !strings.Contains(d["note"].(string), "Saved as a draft only") {
		t.Fatalf("%v", d)
	}
	id := d["id"].(string)
	d = callOK(t, h, "fb_draft_save", args(map[string]any{"id": id, "message": "edited", "page": pageB, "image_attachment": ""}))
	if d["id"] != id || d["message"] != "edited" || d["pageId"] != pageB || d["link"] != "https://example.com/a" {
		t.Fatalf("%v", d)
	}
	// 圖片附件
	img := e.attach(alice, pngBytes)
	if d = callOK(t, h, "fb_draft_save", args(map[string]any{"id": id, "image_attachment": img})); d["imageAttachment"] != img {
		t.Fatalf("%v", d)
	}
	// 讀:單一、清單、狀態與專頁篩選
	if one := callOK(t, h, "fb_drafts", args(map[string]any{"id": id})); one["id"] != id {
		t.Fatalf("%v", one)
	}
	l := callOK(t, h, "fb_drafts", args(map[string]any{}))
	if l["total"] != 1.0 || len(list(t, l["drafts"])) != 1 {
		t.Fatalf("預設只列草稿:%v", l)
	}
	if l = callOK(t, h, "fb_drafts", args(map[string]any{"status": "published"})); l["total"] != 0.0 {
		t.Fatalf("%v", l)
	}
	if l = callOK(t, h, "fb_drafts", args(map[string]any{"status": "all", "page": "Page 222"})); l["total"] != 1.0 {
		t.Fatalf("%v", l)
	}
	for name, a := range map[string]map[string]any{
		"空草稿":    {},
		"壞連結":    {"message": "x", "link": "javascript:alert(1)"},
		"壞時間":    {"message": "x", "proposed_time": "明天"},
		"壞狀態":    {"status": "nope"},
		"不存在的草稿": {"id": "00000000-0000-4000-8000-000000000000", "message": "x"},
	} {
		tool := "fb_draft_save"
		if name == "壞狀態" {
			tool = "fb_drafts"
		}
		isErr, msg := callTool(t, h, "", tool, args(a))
		if !isErr || hasCJK(msg) {
			t.Fatalf("%s:要英文的工具錯誤:%v %s", name, isErr, msg)
		}
	}
	if isErr, msg := callTool(t, h, "", "fb_draft_save", args(map[string]any{"message": "x", "link": "javascript:alert(1)"})); !isErr || !strings.Contains(msg, "link must be an http or https URL") {
		t.Fatalf("%s", msg)
	}
	if isErr, msg := callTool(t, h, "", "fb_draft_save", args(map[string]any{"message": "x", "proposed_time": "tomorrow"})); !isErr || !strings.Contains(msg, "proposed_time must be ISO 8601") {
		t.Fatalf("%s", msg)
	}
	// 已排程的草稿不能用工具改:先由管理員排程
	code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true,"when":`+mustJSON(e.inHours(4))+`}`)
	e.want(200, code, out, "管理員排程")
	if isErr, msg := callTool(t, h, "", "fb_draft_save", args(map[string]any{"id": id, "message": "sneak"})); !isErr || !strings.Contains(msg, "cannot be edited") {
		t.Fatalf("排程中不能改:%v %s", isErr, msg)
	}
}

func TestToolsFeatureGateAndMembership(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	h := e.unified(e.principal(alice))
	args := map[string]any{"org": "o1"}
	callOK(t, h, "fb_pages", args)

	n := e.fg.hits()
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"automation.facebook": false}}); err != nil {
		t.Fatal(err)
	}
	for _, tool := range append(readTools, "fb_draft_save") {
		a := map[string]any{"org": "o1", "message": "x"}
		if isErr, msg := callTool(t, h, "", tool, a); !isErr || !strings.Contains(msg, "automation.facebook") {
			t.Fatalf("功能關掉 %s:%v %s", tool, isErr, msg)
		}
	}
	if e.fg.hits() != n {
		t.Fatal("功能關掉不該連 Graph")
	}
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"automation.facebook": true}}); err != nil {
		t.Fatal(err)
	}
	carol := e.principal(e.login("evo-carol"))
	if isErr, _ := callTool(t, e.unified(carol), "", "fb_pages", args); !isErr || e.fg.hits() != n {
		t.Fatalf("非成員:%v", isErr)
	}
}

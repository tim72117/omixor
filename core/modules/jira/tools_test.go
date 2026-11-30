package jira_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/modules/jira"
)

// MCP 工具 jira_projects、jira_import 經過真的 MCP 端點與真的模組接線,上游是假 Jira

func (e *env) principalOf(token string) *model.Principal {
	e.t.Helper()
	p, err := e.svc.Authenticate(token)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) admin(p *model.Principal) http.Handler {
	return mcp.AdminEndpoint(mcp.AdminEndpointConfig{Resolve: func(*http.Request) (backend.Backend, string, error) {
		return &backend.Local{Svc: e.svc, P: p}, "o1", nil
	}})
}

func (e *env) unified(p *model.Principal) http.Handler {
	return mcp.UnifiedEndpoint(mcp.UnifiedEndpointConfig{Resolve: func(*http.Request) (backend.Backend, error) {
		return &backend.Local{Svc: e.svc, P: p}, nil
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
	res, _ := rpc(t, h, auth, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})["result"].(map[string]any)
	if res == nil {
		t.Fatal("tools/list 失敗")
	}
	out := map[string]map[string]any{}
	for _, d := range res["tools"].([]any) {
		d := d.(map[string]any)
		out[d["name"].(string)] = d
	}
	return out
}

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

func readOnlyOf(p *model.Principal) *model.Principal {
	q := *p
	q.ReadOnly, q.Via = true, model.ViaOAuth
	return &q
}

func TestToolsRegisteredEnglishAndPinned(t *testing.T) {
	var got []string
	for _, tl := range module.Tools() {
		got = append(got, tl.Name)
		for _, s := range []string{tl.Title, tl.Description} {
			if strings.IndexFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
				t.Errorf("%s 的說明要全英文:%s", tl.Name, s)
			}
		}
		if tl.Feature != "development.jira" {
			t.Errorf("%s 的功能:%s", tl.Name, tl.Feature)
		}
	}
	if strings.Join(got, ",") != "jira_projects,jira_import" {
		t.Fatalf("工具:%v", got)
	}
	if x, _ := module.ToolByName("jira_projects"); !x.ReadOnly {
		t.Fatal("jira_projects 是唯讀")
	}
	if x, _ := module.ToolByName("jira_import"); x.ReadOnly {
		t.Fatal("jira_import 會寫入,不能標唯讀")
	}
}

// omx 使用者 token:管理員能列能用;成員看得到但呼叫被擋(組織管理員);輸出不含機密
func TestToolsAdminOnlyAtCallTime(t *testing.T) {
	e, _, _ := cloudEnv(t)
	for name, h := range map[string]http.Handler{"管理端點": e.admin(e.principalOf(e.boss.Token())), "統一入口": e.unified(e.principalOf(e.boss.Token()))} {
		tools := listTools(t, h, "")
		if tools["jira_projects"] == nil || tools["jira_import"] == nil {
			t.Fatalf("%s 要列出 jira 工具", name)
		}
	}
	h := e.admin(e.principalOf(e.boss.Token()))
	isErr, out := callTool(t, h, "", "jira_projects", map[string]any{})
	if isErr || !strings.Contains(out, `"key": "EDU"`) && !strings.Contains(out, `"key":"EDU"`) {
		t.Fatalf("jira_projects:%v %s", isErr, out)
	}
	noSecrets(t, "jira_projects", out)
	e.advance(jira.GapBetweenImports + time.Second)
	isErr, out = callTool(t, h, "", "jira_import", map[string]any{"projects": []any{"EDU"}, "max": 10})
	if isErr || !strings.Contains(out, `"created"`) {
		t.Fatalf("jira_import:%v %s", isErr, out)
	}
	noSecrets(t, "jira_import", out)
	if len(e.issuesByLink()) != 2 {
		t.Fatalf("要匯入兩筆:%d", len(e.issuesByLink()))
	}
	// 閘門:太快再呼叫 → 429 的英文訊息
	if isErr, out = callTool(t, h, "", "jira_import", map[string]any{"projects": []any{"EDU"}}); !isErr || !strings.Contains(out, "every 10 seconds") {
		t.Fatalf("要被閘門擋:%v %s", isErr, out)
	}
	// 成員:列得到,呼叫被擋
	ha := e.admin(e.principalOf(e.alice.Token()))
	for _, n := range []string{"jira_projects", "jira_import"} {
		if isErr, out = callTool(t, ha, "", n, map[string]any{"projects": []any{"EDU"}}); !isErr || strings.Contains(out, "created") {
			t.Fatalf("成員呼叫 %s 要被擋:%s", n, out)
		}
	}
}

// OAuth 唯讀授權:只看得到唯讀的 jira_projects;jira_import 列不到、呼叫不到(模組工具不在 OAuth 寫入白名單)
func TestToolsReadOnlyOAuth(t *testing.T) {
	e, _, _ := cloudEnv(t)
	ro := readOnlyOf(e.principalOf(e.boss.Token()))
	h := e.admin(ro)
	tools := listTools(t, h, "")
	if tools["jira_projects"] == nil || tools["jira_import"] != nil {
		t.Fatalf("唯讀授權:%v", len(tools))
	}
	e.advance(jira.GapBetweenImports + time.Second)
	if isErr, out := callTool(t, h, "", "jira_import", map[string]any{"projects": []any{"EDU"}}); !isErr {
		t.Fatalf("唯讀授權不能匯入:%s", out)
	}
	if len(e.issuesByLink()) != 0 {
		t.Fatal("不該寫入")
	}
	// 讀寫 OAuth(mcp:write)也不行:寫入白名單沒有模組工具
	rw := *e.principalOf(e.boss.Token())
	rw.Via = model.ViaOAuth
	if isErr, out := callTool(t, e.admin(&rw), "", "jira_import", map[string]any{"projects": []any{"EDU"}}); !isErr {
		t.Fatalf("OAuth 寫入授權不能呼叫模組的寫入工具:%s", out)
	}
}

// 角色端點不掛模組工具;角色身分直接呼叫工具函式也被擋
func TestToolsAgentsCannotUse(t *testing.T) {
	e, _, _ := cloudEnv(t)
	h := mcp.AgentEndpoint(mcp.AgentEndpointConfig{Svc: e.svc})
	tools := listTools(t, h, "Bearer "+e.agentAuth)
	if tools["jira_projects"] != nil || tools["jira_import"] != nil {
		t.Fatal("角色端點不該列出 jira 工具")
	}
	for _, n := range []string{"jira_projects", "jira_import"} {
		if isErr, _ := callTool(t, h, "Bearer "+e.agentAuth, n, map[string]any{}); !isErr {
			t.Errorf("角色端點呼叫 %s 要失敗", n)
		}
		tl, _ := module.ToolByName(n)
		ag := &model.Principal{Agent: &model.AgentIdentity{Org: "o1", AgentID: "cto"}, Via: model.ViaAgentCredential}
		_, err := tl.Fn(module.ToolCall{Org: "o1", Backend: &backend.Local{Svc: e.svc, P: ag}, Args: map[string]any{"projects": []any{"EDU"}}})
		if err == nil || !strings.Contains(err.Error(), "Agent credentials cannot use this tool") {
			t.Errorf("%s 對角色身分:%v", n, err)
		}
	}
}

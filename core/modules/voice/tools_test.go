package voice_test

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
	"omixor-core/module"
	"omixor-core/service"
)

// MCP 工具 voice_jobs / voice_submit 經過真的 MCP 端點(統一入口、管理端點、角色端點)與真的模組接線。
// 沒有發佈工具:任何連線都不能經由 MCP 發佈。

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

func asOAuth(p *model.Principal, readOnly bool) *model.Principal {
	q := *p
	q.ReadOnly, q.Via = readOnly, model.ViaOAuth
	return &q
}

func TestToolsListedAndEnglish(t *testing.T) {
	e, _, alice := newEnv(t)
	for name, h := range map[string]http.Handler{
		"統一入口": e.unified(e.principal(alice)), "管理端點": e.admin(e.principal(alice), "o1"),
	} {
		tools := listTools(t, h, "")
		jobs, submit := tools["voice_jobs"], tools["voice_submit"]
		if jobs == nil || submit == nil {
			t.Fatalf("%s:要列出 voice_jobs 與 voice_submit", name)
		}
		if jobs["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Errorf("%s:voice_jobs 要標唯讀", name)
		}
		if ro, _ := submit["annotations"].(map[string]any)["readOnlyHint"].(bool); ro {
			t.Errorf("%s:voice_submit 不是唯讀", name)
		}
		walkCJK("voice_jobs", jobs, t)
		walkCJK("voice_submit", submit, t)
		// 沒有任何發佈工具(模組工具、核心工具都沒有)
		for n := range tools {
			if strings.Contains(strings.ToLower(n), "publish") && strings.HasPrefix(n, "voice") {
				t.Errorf("%s:不能有發佈工具 %s", name, n)
			}
		}
	}
	for _, tl := range module.Tools() {
		if strings.HasPrefix(tl.Name, "voice") && strings.Contains(tl.Name, "publish") {
			t.Errorf("模組不能有發佈工具:%s", tl.Name)
		}
		if tl.Name == "voice_submit" && (tl.ReadOnly || tl.Feature != "pipelines.voice") {
			t.Errorf("voice_submit:%+v", tl)
		}
	}
}

func TestToolSubmitAndJobs(t *testing.T) {
	e, boss, alice := newEnv(t)
	hBoss := e.unified(e.principal(boss))
	hAlice := e.unified(e.principal(alice))
	args := func(m map[string]any) map[string]any { m["org"] = "o1"; return m }

	// 成員不能送(管理員才行);非成員也不行
	if isErr, msg := callTool(t, hAlice, "", "voice_submit", args(map[string]any{"script": script1})); !isErr {
		t.Fatalf("成員送工作:%v %s", isErr, msg)
	}
	carol := e.principal(e.login("evo-carol"))
	if isErr, _ := callTool(t, e.unified(carol), "", "voice_submit", args(map[string]any{"script": script1})); !isErr {
		t.Fatal("非成員送工作要失敗")
	}
	// 壞路徑:英文錯誤,沒建工作
	for _, s := range []string{"../x.voice.json", "a/b.json", ""} {
		if isErr, msg := callTool(t, hBoss, "", "voice_submit", args(map[string]any{"script": s})); !isErr || hasCJK(msg) {
			t.Fatalf("壞 script %q:%v %s", s, isErr, msg)
		}
	}
	// 管理員送:預設 kind = batch;options 帶進去
	out := callOK(t, hBoss, "voice_submit", args(map[string]any{"script": script1, "options": map[string]any{"limit": 3}}))
	job := out["job"].(map[string]any)
	if job["kind"] != "batch" || job["state"] != "queued" || !strings.Contains(out["note"].(string), "no tool for publishing") || hasCJK(out["note"].(string)) {
		t.Fatalf("%v", out)
	}
	if o, _ := json.Marshal(job["options"]); string(o) != `{"limit":3}` {
		t.Fatalf("options:%s", o)
	}
	// 管理端點(組織取自路徑)
	callOK(t, e.admin(e.principal(boss), "o1"), "voice_submit", map[string]any{"kind": "collect", "script": script2})

	// 清單:成員可讀;id 讀詳情(diff 截短)
	id := job["id"].(string)
	list := callOK(t, hAlice, "voice_jobs", args(map[string]any{}))
	if list["total"] != 2.0 || len(list["jobs"].([]any)) != 2 || !strings.Contains(list["note"].(string), "no tool for publishing") {
		t.Fatalf("%v", list)
	}
	if only := callOK(t, hAlice, "voice_jobs", args(map[string]any{"state": "queued"})); only["total"] != 2.0 {
		t.Fatalf("%v", only)
	}
	if none := callOK(t, hAlice, "voice_jobs", args(map[string]any{"state": "review"})); none["total"] != 0.0 {
		t.Fatalf("%v", none)
	}
	if isErr, _ := callTool(t, hAlice, "", "voice_jobs", args(map[string]any{"state": "bogus"})); !isErr {
		t.Fatal("壞狀態要失敗")
	}
	detail := callOK(t, hAlice, "voice_jobs", args(map[string]any{"id": id}))
	if detail["id"] != id || detail["state"] != "queued" {
		t.Fatalf("%v", detail)
	}
	if isErr, _ := callTool(t, hAlice, "", "voice_jobs", args(map[string]any{"id": "00000000-0000-0000-0000-000000000000"})); !isErr {
		t.Fatal("找不到要失敗")
	}
	// 詳情的 diff 與紀錄截短
	e.next(boss, "a") // 領走第一個(id)
	lines := make([]string, 0, 2000)
	for i := 0; i < 1000; i++ {
		lines = append(lines, `"k`+strings.Repeat("0", 5)+string(rune('a'+i%26))+`": `+string(rune('0'+i%10))+`,`)
	}
	after := "{\n" + strings.Join(lines, "\n") + "\n\"z\": 0\n}\n"
	file := map[string]any{"path": script1, "after": after, "sha256": sha(after)}
	logTxt := strings.Repeat("x", 6000) + "TAIL"
	if code, o := e.report(boss, id, map[string]any{"state": "done", "result": map[string]any{"files": []any{file}, "audio": []any{audioOK(1)}, "log": logTxt}}); code != 200 {
		t.Fatalf("%d %s", code, o)
	}
	d := callOK(t, hAlice, "voice_jobs", args(map[string]any{"id": id}))
	f := d["files"].([]any)[0].(map[string]any)
	if len([]rune(f["diff"].(string))) > 4000 || f["diffTruncated"] != true || !strings.HasSuffix(d["log"].(string), "TAIL") || len(d["log"].(string)) > 4000 {
		t.Fatalf("要截短:diff=%d log=%d", len(f["diff"].(string)), len(d["log"].(string)))
	}
}

// OAuth:唯讀授權看得到 voice_jobs、看不到也呼叫不到 voice_submit;寫入授權(mcp:write)也不行(模組工具不在 OAuth 寫入白名單)
func TestToolsOAuth(t *testing.T) {
	e, boss, _ := newEnv(t)
	for name, p := range map[string]*model.Principal{"唯讀": asOAuth(e.principal(boss), true), "寫入": asOAuth(e.principal(boss), false)} {
		for ep, h := range map[string]http.Handler{"統一入口": e.unified(p), "管理端點": e.admin(p, "o1")} {
			tools := listTools(t, h, "")
			if tools["voice_submit"] != nil {
				t.Errorf("OAuth %s %s:不該列出 voice_submit", name, ep)
			}
			if tools["voice_jobs"] == nil {
				t.Errorf("OAuth %s %s:要列出 voice_jobs", name, ep)
			}
			isErr, _ := callTool(t, h, "", "voice_submit", map[string]any{"org": "o1", "script": script1})
			if !isErr {
				t.Errorf("OAuth %s %s:voice_submit 要失敗", name, ep)
			}
		}
	}
	var n int
	_ = e.st.ModuleDB().QueryRow(t.Context(), `select count(*) from omixor_voice_jobs`).Scan(&n)
	if n != 0 {
		t.Fatalf("OAuth 不能建工作:%d", n)
	}
}

func TestToolsAbsentFromAgentEndpoint(t *testing.T) {
	e, boss, _ := newEnv(t)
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
	auth := "Bearer cto:" + c.Credential.Secret
	h := mcp.AgentEndpoint(mcp.AgentEndpointConfig{Svc: e.svc})
	tools := listTools(t, h, auth)
	if tools["voice_jobs"] != nil || tools["voice_submit"] != nil {
		t.Error("角色端點不該列出 voice 工具")
	}
	if isErr, _ := callTool(t, h, auth, "voice_submit", map[string]any{"script": script1}); !isErr {
		t.Error("角色端點呼叫要失敗")
	}
}

func TestToolFeatureGate(t *testing.T) {
	e, boss, _ := newEnv(t)
	h := e.unified(e.principal(boss))
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"pipelines.voice": false}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"voice_jobs", "voice_submit"} {
		isErr, msg := callTool(t, h, "", name, map[string]any{"org": "o1", "script": script1})
		if !isErr || !strings.Contains(msg, "pipelines.voice") {
			t.Fatalf("%s 功能關掉:%v %s", name, isErr, msg)
		}
	}
	var n int
	_ = e.st.ModuleDB().QueryRow(t.Context(), `select count(*) from omixor_voice_jobs`).Scan(&n)
	if n != 0 {
		t.Fatal("功能關掉不該建工作")
	}
}

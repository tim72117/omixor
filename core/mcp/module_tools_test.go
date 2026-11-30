package mcp_test

import (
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

// 模組工具(core/module 的 Tools):管理端點、統一入口列出並執行;唯讀授權只開放標 ReadOnly 的;沒編進來就不存在。

const fakeFeature = "development.board"

// registerFake 註冊假模組:fake_read(唯讀)、fake_write(預設不是唯讀)、fake_gated(屬於 fakeFeature)
func registerFake(t *testing.T) {
	t.Helper()
	schema := map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}, "required": []string{}, "additionalProperties": false}
	echo := func(c module.ToolCall) (any, error) {
		who := ""
		if l, ok := c.Backend.(*backend.Local); ok {
			who = l.P.User.Email
		}
		return map[string]any{"org": c.Org, "text": c.Args["text"], "who": who}, nil
	}
	module.RegisterForTest(t, module.Module{ID: "fake", Tools: []module.ModuleTool{
		{Name: "fake_read", Title: "Fake read", Description: "Reads.", Schema: schema, ReadOnly: true, Fn: echo},
		{Name: "fake_write", Title: "Fake write", Description: "Writes.", Schema: schema, Fn: echo},
		{Name: "fake_gated", Title: "Fake gated", Description: "Needs a feature.", Schema: schema, ReadOnly: true, Feature: fakeFeature, Fn: echo},
	}})
}

func listedTools(t *testing.T, h http.Handler) map[string]map[string]any {
	t.Helper()
	w := rpcPost(h, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, "")
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, d := range m["result"].(map[string]any)["tools"].([]any) {
		d := d.(map[string]any)
		out[d["name"].(string)] = d
	}
	return out
}

func TestModuleToolsListedAndCalledOnBothEndpoints(t *testing.T) {
	registerFake(t)
	u := newUni(t)
	for _, ep := range []struct {
		name string
		h    http.Handler
		args func(map[string]any) map[string]any
	}{
		{"統一入口", u.unified, func(m map[string]any) map[string]any { m["org"] = "lab"; return m }},
		{"管理端點", u.old, func(m map[string]any) map[string]any { return m }},
	} {
		t.Run(ep.name, func(t *testing.T) {
			tools := listedTools(t, ep.h)
			for _, n := range []string{"fake_read", "fake_write", "fake_gated"} {
				if tools[n] == nil {
					t.Fatalf("omx_ 連線要列出 %s", n)
				}
			}
			ann := tools["fake_read"]["annotations"].(map[string]any)
			if ann["readOnlyHint"] != true || tools["fake_write"]["annotations"].(map[string]any)["readOnlyHint"] != false {
				t.Fatal("readOnlyHint 要照 ReadOnly")
			}
			r := callRes(t, ep.h, "fake_write", ep.args(map[string]any{"text": "hi"}))
			if r.isErr {
				t.Fatal(r.all())
			}
			if o := r.obj(t); o["org"] != "lab" || o["text"] != "hi" || o["who"] != "boss@x" {
				t.Fatalf("組織、參數、身分要帶進模組:%v", o)
			}
		})
	}
}

func TestModuleToolsReadOnlyOAuth(t *testing.T) {
	registerFake(t)
	u := newUni(t)
	ro := u.readOnlyEndpoint()
	tools := listedTools(t, ro)
	if tools["fake_read"] == nil || tools["fake_write"] != nil {
		t.Fatalf("唯讀授權只看得到 ReadOnly 的模組工具:read=%v write=%v", tools["fake_read"] != nil, tools["fake_write"] != nil)
	}
	if r := callRes(t, ro, "fake_read", map[string]any{"org": "lab"}); r.isErr {
		t.Fatal(r.all())
	}
	if r := callRes(t, ro, "fake_write", map[string]any{"org": "lab"}); !r.isErr || !strings.Contains(r.all(), mcp.ReadOnlyMessage) {
		t.Fatalf("寫入型模組工具要被唯讀擋掉:%v", r.all())
	}
	// 管理端點的唯讀授權也一樣
	roAdmin := u.writeAdmin(u.oauthPrincipal(u.boss.User, true), "lab")
	if r := callRes(t, roAdmin, "fake_write", map[string]any{}); !r.isErr || !strings.Contains(r.all(), mcp.ReadOnlyMessage) {
		t.Fatal(r.all())
	}
	if r := callRes(t, roAdmin, "fake_read", map[string]any{}); r.isErr {
		t.Fatal(r.all())
	}
}

// 讀寫(mcp:write)與管理員(mcp:admin)授權:模組的寫入工具不在白名單,仍然不開放;唯讀的模組工具照開
func TestModuleToolsOAuthWriteDoesNotOpenModuleWrite(t *testing.T) {
	registerFake(t)
	u := newUni(t)
	p := u.oauthPrincipal(u.boss.User, false)
	for name, h := range map[string]http.Handler{"統一入口": u.writeUnified(p), "管理端點": u.writeAdmin(p, "lab")} {
		args := map[string]any{"org": "lab"}
		if r := callRes(t, h, "fake_read", args); r.isErr {
			t.Fatalf("%s:%s", name, r.all())
		}
		if r := callRes(t, h, "fake_write", args); !r.isErr || !strings.Contains(r.all(), mcp.OAuthNotAvailableMessage) {
			t.Fatalf("%s:模組寫入工具不該開放給 OAuth:%s", name, r.all())
		}
	}
}

func TestIsReadOnlyToolIncludesOnlyFlaggedModuleTools(t *testing.T) {
	if mcp.IsReadOnlyTool("fake_read") {
		t.Fatal("沒編進來的模組工具不是唯讀工具")
	}
	registerFake(t)
	if !mcp.IsReadOnlyTool("fake_read") || mcp.IsReadOnlyTool("fake_write") || !mcp.IsReadOnlyTool("issues") || mcp.IsReadOnlyTool("issue_create") {
		t.Fatal("唯讀 = 核心唯讀工具 + 標了 ReadOnly 的模組工具")
	}
	if mcp.ReadOnlyTools["fake_read"] {
		t.Fatal("ReadOnlyTools 是固定名單,不併入模組工具")
	}
}

func TestModuleToolsAbsentWhenNotCompiledIn(t *testing.T) {
	u := newUni(t)
	for _, h := range []http.Handler{u.unified, u.old, u.readOnlyEndpoint()} {
		tools := listedTools(t, h)
		for n := range tools {
			if strings.HasPrefix(n, "fake_") {
				t.Fatalf("模組沒編進來,不該列出 %s", n)
			}
		}
	}
	var m map[string]any
	_ = json.Unmarshal(rpcPost(u.unified, rpcReq(1, "fake_read", map[string]any{"org": "lab"}), "").Body.Bytes(), &m)
	if m["error"] == nil {
		t.Fatalf("沒編進來的工具呼叫要是「沒有這個工具」:%v", m)
	}
}

func TestModuleToolFeatureGate(t *testing.T) {
	registerFake(t)
	u := newUni(t)
	args := map[string]any{"org": "lab"}
	if r := callRes(t, u.unified, "fake_gated", args); r.isErr {
		t.Fatalf("功能預設開,要能呼叫:%s", r.all())
	}
	if _, err := u.svc.SaveSystemSettings(u.boss, "lab", service.SystemSettingsInput{Features: map[string]bool{fakeFeature: false}}); err != nil {
		t.Fatal(err)
	}
	r := callRes(t, u.unified, "fake_gated", args)
	if !r.isErr || !strings.Contains(r.all(), fakeFeature+" feature is turned off") {
		t.Fatalf("組織關掉功能要拒絕:%s", r.all())
	}
	// 其他組織不受影響;不看功能的工具照常
	if r := callRes(t, u.unified, "fake_gated", map[string]any{"org": "lab2"}); r.isErr {
		t.Fatalf("lab2 沒關:%s", r.all())
	}
	if r := callRes(t, u.unified, "fake_read", args); r.isErr {
		t.Fatal(r.all())
	}
}

// 宿主工具(cfg.Tools、HostTools)和模組工具同名:宿主贏,模組那份略過,不 panic、tools/list 只有一個、呼叫走宿主的。
// (console 還有自己的 github、gcp 工具,同一個執行檔也編進 integrations 模組時就是這個情況)
func TestModuleToolSkippedWhenHostProvidesSameName(t *testing.T) {
	registerFake(t) // fake_read 是模組工具
	u := newUni(t)
	hostTool := mcp.Tool{Def: mcp.ToolDef("fake_read", "Host read", "Host version.", true, map[string]any{"type": "object", "properties": map[string]any{}, "required": []string{}}),
		Fn: func(*mcp.Call) (any, error) { return map[string]any{"from": "host"}, nil }}
	resolveBk := func(p *model.Principal) (backend.Backend, error) { return &backend.Local{Svc: u.svc, P: p}, nil }

	// 管理端點:cfg.Tools 同名
	admin := mcp.AdminEndpoint(mcp.AdminEndpointConfig{Tools: []mcp.Tool{hostTool},
		Resolve: func(*http.Request) (backend.Backend, string, error) {
			b, err := resolveBk(u.boss)
			return b, "lab", err
		}})
	if r := callRes(t, admin, "fake_read", map[string]any{}); r.isErr || r.obj(t)["from"] != "host" {
		t.Fatalf("管理端點要走宿主的:%s", r.all())
	}
	n := 0
	for name := range listedTools(t, admin) {
		if name == "fake_read" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("tools/list 只該有一個 fake_read:%d", n)
	}

	// 統一入口:HostTools 同名(宿主工具只給 OAuth;omx_ 連線當作不存在,模組那份也不補上)
	host := []mcp.HostTool{{Tool: hostTool, Tier: mcp.TierRead}}
	uni := func(p *model.Principal) http.Handler {
		return mcp.UnifiedEndpoint(mcp.UnifiedEndpointConfig{HostTools: host,
			Resolve: func(*http.Request) (backend.Backend, error) { return resolveBk(p) }})
	}
	if r := callRes(t, uni(u.oauthPrincipal(u.boss.User, true)), "fake_read", map[string]any{"org": "lab"}); r.isErr || r.obj(t)["from"] != "host" {
		t.Fatalf("OAuth 唯讀要走宿主的:%s", r.all())
	}
	if listedTools(t, uni(u.boss))["fake_read"] != nil {
		t.Fatal("omx_ 連線:宿主工具不存在,同名的模組工具也不該出現(宿主贏)")
	}
	// 沒有同名時模組工具照常(其他模組工具不受影響)
	if listedTools(t, uni(u.boss))["fake_write"] == nil {
		t.Fatal("沒同名的模組工具照常列出")
	}
}

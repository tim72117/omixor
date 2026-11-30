package module_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"omixor-core/module"
)

func panicsWith(t *testing.T, name string, want string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("%s:應該 panic", name)
		}
		if msg, _ := r.(string); !strings.Contains(msg, want) {
			t.Fatalf("%s:panic 訊息 %q 應含 %q", name, r, want)
		}
	}()
	fn()
}

func mig(v int, tables ...string) module.Migration {
	return module.Migration{Version: v, Name: "m", SQL: "CREATE TABLE x()", Tables: tables}
}

func TestTablePrefix(t *testing.T) {
	if got := module.TablePrefix("My-Mod.1"); got != "omixor_my_mod_1_" {
		t.Fatal(got)
	}
}

func TestMigrationValidation(t *testing.T) {
	cases := []struct {
		name, want string
		migs       []module.Migration
	}{
		{"版本不是從 1 開始", "嚴格遞增", []module.Migration{mig(2, "omixor_mv_a")}},
		{"版本重複", "嚴格遞增", []module.Migration{mig(1, "omixor_mv_a"), mig(1, "omixor_mv_b")}},
		{"版本跳號", "嚴格遞增", []module.Migration{mig(1, "omixor_mv_a"), mig(3, "omixor_mv_b")}},
		{"SQL 空白", "SQL 空白", []module.Migration{{Version: 1, Name: "m", SQL: "  ", Tables: []string{"omixor_mv_a"}}}},
		{"名稱空白", "名稱空白", []module.Migration{{Version: 1, SQL: "x", Tables: []string{"omixor_mv_a"}}}},
		{"沒宣告表", "Tables", []module.Migration{mig(1)}},
		{"表名前綴錯", "omixor_mv_", []module.Migration{mig(1, "omixor_other_a")}},
		{"表名只有前綴", "omixor_mv_", []module.Migration{mig(1, "omixor_mv_")}},
		{"表名大寫", "omixor_mv_", []module.Migration{mig(1, "omixor_mv_A")}},
		{"表名含符號", "omixor_mv_", []module.Migration{mig(1, "omixor_mv_a;drop")}},
	}
	for _, c := range cases {
		panicsWith(t, c.name, c.want, func() {
			module.RegisterForTest(t, module.Module{ID: "mv", Migrations: c.migs})
		})
		if module.Has("mv") {
			t.Fatalf("%s:失敗的註冊不該留下模組", c.name)
		}
	}
	module.RegisterForTest(t, module.Module{ID: "mv", Migrations: []module.Migration{mig(1, "omixor_mv_a"), mig(2, "omixor_mv_b", "omixor_mv_c")}})
}

func TestMigrationsOrder(t *testing.T) {
	module.RegisterForTest(t, module.Module{ID: "mo-b", Migrations: []module.Migration{mig(1, "omixor_mo_b_t")}})
	module.RegisterForTest(t, module.Module{ID: "mo-none"})
	module.RegisterForTest(t, module.Module{ID: "mo-a", Migrations: []module.Migration{mig(1, "omixor_mo_a_t"), mig(2, "omixor_mo_a_u")}})
	var ids []string
	for _, mm := range module.Migrations() {
		if strings.HasPrefix(mm.Module, "mo-") {
			ids = append(ids, mm.Module)
		}
	}
	if !reflect.DeepEqual(ids, []string{"mo-a", "mo-b"}) {
		t.Fatalf("要依模組 id 排序且略過沒遷移的模組:%v", ids)
	}
}

func web(routes ...module.WebRoute) *module.WebSurface { return &module.WebSurface{Routes: routes} }

func TestWebValidation(t *testing.T) {
	ok := "GET /api/orgs/{org}/things"
	cases := []struct {
		name, want string
		r          module.WebRoute
	}{
		{"沒有方法", "GET 或 POST", module.WebRoute{Pattern: "/api/orgs/{org}/x", Kind: module.WebRead}},
		{"DELETE", "GET 或 POST", module.WebRoute{Pattern: "DELETE /api/orgs/{org}/x", Kind: module.WebWrite}},
		{"路徑不在 orgs 底下", "底下", module.WebRoute{Pattern: "GET /api/other/x", Kind: module.WebRead}},
		{"只有前綴", "底下", module.WebRoute{Pattern: "GET /api/orgs/{org}/", Kind: module.WebRead}},
		{"Kind 不合法", "Kind", module.WebRoute{Pattern: ok}},
		{"admin", "/api/admin", module.WebRoute{Pattern: "GET /api/orgs/{org}/x/api/admin", Kind: module.WebRead}},
		{"claim", "claim", module.WebRoute{Pattern: "POST /api/orgs/{org}/tasks/claim", Kind: module.WebWrite}},
		{"worker 大寫", "worker", module.WebRoute{Pattern: "GET /api/orgs/{org}/Workers", Kind: module.WebRead}},
		{"token", "token", module.WebRoute{Pattern: "GET /api/orgs/{org}/Token", Kind: module.WebRead}},
		{"pair", "pair", module.WebRoute{Pattern: "POST /api/orgs/{org}/pairing", Kind: module.WebWrite}},
		{"憑證寫入沒限流", "Throttle", module.WebRoute{Pattern: "POST /api/orgs/{org}/cred", Kind: module.WebCredentialWrite}},
		{"發布沒限流", "Throttle", module.WebRoute{Pattern: "POST /api/orgs/{org}/pub", Kind: module.WebPublish, Throttle: " "}},
	}
	for _, c := range cases {
		panicsWith(t, c.name, c.want, func() { module.RegisterForTest(t, module.Module{ID: "wv", Web: web(c.r)}) })
		if module.Has("wv") {
			t.Fatalf("%s:失敗的註冊不該留下模組", c.name)
		}
	}
	panicsWith(t, "同模組重複", "重複", func() {
		module.RegisterForTest(t, module.Module{ID: "wv", Web: web(
			module.WebRoute{Pattern: ok, Kind: module.WebRead}, module.WebRoute{Pattern: ok, Kind: module.WebRead})})
	})
	module.RegisterForTest(t, module.Module{ID: "wv", Web: web(
		module.WebRoute{Pattern: ok, Kind: module.WebRead},
		module.WebRoute{Pattern: "POST /api/orgs/{org}/cred", Kind: module.WebCredentialWrite, Throttle: "cred"},
		module.WebRoute{Pattern: "POST /api/orgs/{org}/pub", Kind: module.WebPublish, Throttle: "pub"})})
	panicsWith(t, "跨模組重複", "重複", func() {
		module.RegisterForTest(t, module.Module{ID: "wv2", Web: web(module.WebRoute{Pattern: ok, Kind: module.WebRead})})
	})
}

func TestWebAggregation(t *testing.T) {
	module.RegisterForTest(t, module.Module{ID: "wa-b", Web: &module.WebSurface{
		Routes: []module.WebRoute{{Pattern: "GET /api/orgs/{org}/b", Kind: module.WebRead}},
		Caps:   module.WebCaps{Sections: []string{"s2", "s1"}, Tabs: map[string][]string{"s1": {"t2", "t3"}}},
	}})
	module.RegisterForTest(t, module.Module{ID: "wa-a", Web: &module.WebSurface{
		Routes: []module.WebRoute{{Pattern: "GET /api/orgs/{org}/a1", Kind: module.WebRead}, {Pattern: "POST /api/orgs/{org}/a2", Kind: module.WebWrite}},
		Caps:   module.WebCaps{Sections: []string{"s1"}, Tabs: map[string][]string{"s1": {"t1", "t2"}, "s9": {"x"}}},
	}})
	module.RegisterForTest(t, module.Module{ID: "wa-none"})
	var pats []string
	for _, r := range module.WebRoutes() {
		pats = append(pats, r.Pattern)
	}
	if !reflect.DeepEqual(pats, []string{"GET /api/orgs/{org}/a1", "POST /api/orgs/{org}/a2", "GET /api/orgs/{org}/b"}) {
		t.Fatalf("路由順序:%v", pats)
	}
	caps := module.WebCapabilities()
	if !reflect.DeepEqual(caps.Sections, []string{"s1", "s2"}) {
		t.Fatalf("區段:%v", caps.Sections)
	}
	if !reflect.DeepEqual(caps.Tabs["s1"], []string{"t1", "t2", "t3"}) || !reflect.DeepEqual(caps.Tabs["s9"], []string{"x"}) {
		t.Fatalf("分頁:%v", caps.Tabs)
	}
}

func TestStartAll(t *testing.T) {
	var log []string
	mk := func(id string, panicStart bool) module.Module {
		return module.Module{ID: id, Start: func(ctx context.Context, rt module.Runtime) func() {
			if rt.Svc != nil || ctx == nil {
				t.Error("Runtime/ctx 要原樣傳入")
			}
			log = append(log, "start-"+id)
			if panicStart {
				panic("boom")
			}
			return func() { log = append(log, "stop-"+id) }
		}}
	}
	module.RegisterForTest(t, mk("st-c", false))
	module.RegisterForTest(t, mk("st-a", false))
	module.RegisterForTest(t, module.Module{ID: "st-none"})
	module.RegisterForTest(t, mk("st-b", true))
	module.RegisterForTest(t, module.Module{ID: "st-nilstop", Start: func(context.Context, module.Runtime) func() { log = append(log, "start-st-nilstop"); return nil }})
	stop := module.StartAll(context.Background(), module.Runtime{})
	stop()
	stop() // 重複呼叫只停一次
	want := "start-st-a,start-st-b,start-st-c,start-st-nilstop,stop-st-c,stop-st-a"
	if got := strings.Join(log, ","); got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestStartAllStopPanicContinues(t *testing.T) {
	var log []string
	module.RegisterForTest(t, module.Module{ID: "sp-a", Start: func(context.Context, module.Runtime) func() { return func() { log = append(log, "a") } }})
	module.RegisterForTest(t, module.Module{ID: "sp-b", Start: func(context.Context, module.Runtime) func() { return func() { panic("x") } }})
	module.StartAll(context.Background(), module.Runtime{})()
	if strings.Join(log, ",") != "a" {
		t.Fatalf("stop panic 不能擋住其他模組:%v", log)
	}
}

func TestRejectSingleProcess(t *testing.T) {
	if err := module.RejectSingleProcess("cloud"); err != nil {
		t.Fatalf("沒有單行程模組:%v", err)
	}
	module.RegisterForTest(t, module.Module{ID: "sp-z", SingleProcess: true})
	module.RegisterForTest(t, module.Module{ID: "sp-y", SingleProcess: true})
	module.RegisterForTest(t, module.Module{ID: "sp-ok"})
	err := module.RejectSingleProcess("cloud")
	if err == nil || !strings.Contains(err.Error(), "sp-y、sp-z") || strings.Contains(err.Error(), "sp-ok") {
		t.Fatalf("要列出所有單行程模組:%v", err)
	}
	if err := module.RejectSingleProcess("local"); err != nil {
		t.Fatalf("非雲端放行:%v", err)
	}
}

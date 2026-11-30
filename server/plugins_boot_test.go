package server

// 模組啟動接線(core/module 的遷移、登記、背景工作與租約)在伺服器端的測試。
// 用假模組(module.RegisterForTest),每個測試最多開一個資料庫。

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/module"
	"omixor-core/moduledb"
	"omixor-core/storetest"
)

const widgetsTable = "omixor_widgets_things"

func widgetsMigrations() []module.Migration {
	return []module.Migration{{Version: 1, Name: "things", Tables: []string{widgetsTable},
		SQL: `create table if not exists ` + widgetsTable + ` (id text primary key, v int not null)`}}
}

func tableExists(t *testing.T, db moduledb.DB, name string) bool {
	t.Helper()
	var ok bool
	if err := db.QueryRow(context.Background(), `select to_regclass($1) is not null`, name).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func quietLog(string, ...any) {}

// 模組啟動時建表、記錄表有列、第二次啟動不重做;Start 拿到可用的 DB 與租約(兩個執行環境競爭只有一個拿到)、stop 會放掉租約
func TestModuleBootMigratesAndStarts(t *testing.T) {
	var mu sync.Mutex
	var leases []bool
	var rows int
	module.RegisterForTest(t, module.Module{ID: "widgets", Name: "Widgets", Migrations: widgetsMigrations(),
		Start: func(ctx context.Context, rt module.Runtime) func() {
			if _, err := rt.DB.Exec(ctx, `insert into `+widgetsTable+` (id, v) values ($1, 1) on conflict do nothing`, "a"); err != nil {
				t.Error(err)
			}
			var n int
			if err := rt.DB.QueryRow(ctx, `select count(*) from `+widgetsTable).Scan(&n); err != nil {
				t.Error(err)
			}
			release, ok, err := rt.Lease(ctx, "widgets")
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			leases, rows = append(leases, ok), n
			mu.Unlock()
			return func() {
				if release != nil {
					release()
				}
			}
		}})
	pg := storetest.New(t)
	ctx := context.Background()
	if tableExists(t, pg.ModuleDB(), widgetsTable) {
		t.Fatal("啟動前不該有表")
	}
	for i := 0; i < 2; i++ { // 第二次重跑:冪等
		if err := module.Migrate(ctx, pg, quietLog); err != nil {
			t.Fatal(err)
		}
	}
	if !tableExists(t, pg.ModuleDB(), widgetsTable) {
		t.Fatal("遷移後要有表")
	}
	// 只看 widgets 的記錄:把其他編進來的外掛當成「在」,它們的遷移記錄就不列
	others := slices.DeleteFunc(module.IDs(), func(id string) bool { return id == "widgets" })
	ledger, err := pg.DetachedModules(ctx, others)
	if err != nil || len(ledger) != 1 || ledger[0].Module != "widgets" || ledger[0].Migrations != 1 {
		t.Fatalf("記錄表應只有 widgets 一筆遷移:%+v %v", ledger, err)
	}
	if det, _ := pg.DetachedModules(ctx, module.IDs()); len(det) != 0 {
		t.Fatalf("編進來的模組不算脫離:%+v", det)
	}

	stop1 := module.Start(ctx, nil, pg)
	stop2 := module.Start(ctx, nil, pg)
	mu.Lock()
	got, n := append([]bool{}, leases...), rows
	mu.Unlock()
	if len(got) != 2 || !got[0] || got[1] || n != 1 {
		t.Fatalf("租約:第一個要拿到、第二個不行;DB 要能讀寫:%v rows=%d", got, n)
	}
	stop2()
	stop1() // 放掉租約
	stop3 := module.Start(ctx, nil, pg)
	defer stop3()
	mu.Lock()
	last := leases[len(leases)-1]
	mu.Unlock()
	if !last {
		t.Fatal("stop 之後租約要能再被拿到")
	}
}

// 沒編進來的模組:全新資料庫沒有它的表;編進來之後有;之後拿掉:啟動成功、schema-check 報脫離警告;
// purge 沒 --confirm 拒絕、有 --confirm 才刪;編進來的模組 purge 一律拒絕
func TestModuleDetachedAndPurge(t *testing.T) {
	pg := storetest.New(t)
	ctx := context.Background()
	if err := module.Migrate(ctx, pg, quietLog); err != nil {
		t.Fatal(err)
	}
	if tableExists(t, pg.ModuleDB(), widgetsTable) {
		t.Fatal("模組沒編進來,不該有它的表")
	}
	run := func(args ...string) (int, string, string) {
		var out, errw bytes.Buffer
		code := RunModulesCommand(ctx, args, pg, &out, &errw)
		return code, out.String(), errw.String()
	}
	t.Run("compiled-in", func(t *testing.T) {
		module.RegisterForTest(t, module.Module{ID: "widgets", Name: "Widgets", Migrations: widgetsMigrations()})
		if err := module.Migrate(ctx, pg, quietLog); err != nil {
			t.Fatal(err)
		}
		if !tableExists(t, pg.ModuleDB(), widgetsTable) {
			t.Fatal("編進來要有表")
		}
		if code, _, errw := run("purge", "widgets", "--confirm"); code != 2 || !strings.Contains(errw, "compiled into this build") {
			t.Fatalf("編進來的模組要拒絕 purge:%d %s", code, errw)
		}
		if code, out, _ := run("list"); code != 0 || !strings.Contains(out, "widgets: 1 of 1 migrations applied") {
			t.Fatalf("list:%d %s", code, out)
		}
		if !tableExists(t, pg.ModuleDB(), widgetsTable) {
			t.Fatal("拒絕後表還在")
		}
	})
	// 模組拿掉了(子測試的 Cleanup 已移除註冊)
	var warned []string
	if err := module.Migrate(ctx, pg, func(f string, a ...any) { warned = append(warned, f) }); err != nil {
		t.Fatalf("模組拿掉後啟動要成功:%v", err)
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "modules purge") {
		t.Fatalf("要印一行脫離警告:%v", warned)
	}
	rep, err := pg.CheckSchema()
	if err != nil || !rep.OK || len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "widgets") {
		t.Fatalf("schema-check 要有脫離警告且仍 ok:%+v %v", rep, err)
	}
	if code, out, _ := run("list"); code != 0 || !strings.Contains(out, "widgets: 1 migrations") || !strings.Contains(out, widgetsTable) {
		t.Fatalf("list 要列出脫離的模組:%d %s", code, out)
	}
	code, out, errw := run("purge", "widgets")
	if code != 2 || !strings.Contains(errw, "--confirm") || !strings.Contains(out, widgetsTable) || !tableExists(t, pg.ModuleDB(), widgetsTable) {
		t.Fatalf("沒 --confirm 要拒絕、先列出會刪什麼、表還在:%d %q %q", code, out, errw)
	}
	if code, _, errw := run("purge", "nope", "--confirm"); code != 2 {
		t.Fatalf("不存在的模組:%d %s", code, errw)
	}
	if code, _, errw := run("purge", "widgets", "--confirm"); code != 0 {
		t.Fatalf("purge:%d %s", code, errw)
	}
	if tableExists(t, pg.ModuleDB(), widgetsTable) {
		t.Fatal("purge 後表要不見")
	}
	if rep, err := pg.CheckSchema(); err != nil || len(rep.Warnings) != 0 {
		t.Fatalf("purge 後沒有警告:%+v %v", rep, err)
	}
}

// 單行程模組:雲端啟動被拒絕(訊息帶模組 id),本機守護服務正常啟動
func TestSingleProcessModule(t *testing.T) {
	module.RegisterForTest(t, module.Module{ID: "solo", Name: "Solo", SingleProcess: true})
	if err := module.RejectSingleProcess(DistCloud); err == nil || !strings.Contains(err.Error(), "solo") {
		t.Fatalf("雲端要拒絕單行程模組:%v", err)
	}
	l, err := OpenLocal(LocalConfig{DatabaseURL: testDB(t), DataDir: t.TempDir(), Token: testTok, User: "tim"})
	if err != nil {
		t.Fatalf("本機要放行單行程模組:%v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
}

// 本機:模組在 Start 持有租約(佔著連線池的連線),Close 要先停模組再關資料庫,不能卡住;
// 模組拿掉後重開同一個資料庫仍能啟動,schema-check 路由回傳脫離警告
func TestLocalShutdownOrderAndDetachedRoute(t *testing.T) {
	db, dir := testDB(t), t.TempDir()
	stopped := make(chan struct{})
	t.Run("with-module", func(t *testing.T) {
		module.RegisterForTest(t, module.Module{ID: "widgets", Name: "Widgets", Migrations: widgetsMigrations(),
			Start: func(ctx context.Context, rt module.Runtime) func() {
				release, ok, err := rt.Lease(ctx, "widgets")
				if err != nil || !ok {
					t.Errorf("要拿到租約:%v %v", ok, err)
					return func() {}
				}
				return func() { release(); close(stopped) }
			}})
		l, err := OpenLocal(LocalConfig{DatabaseURL: db, DataDir: dir, Token: testTok, User: "tim"})
		if err != nil {
			t.Fatal(err)
		}
		l.StartModules(context.Background())
		done := make(chan error, 1)
		go func() { done <- l.Close() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("Close 卡住:模組沒有在關資料庫之前停掉")
		}
		select {
		case <-stopped:
		default:
			t.Fatal("Close 要呼叫模組的 stop")
		}
	})
	l, err := OpenLocal(LocalConfig{DatabaseURL: db, DataDir: dir, Token: testTok + "2", User: "tim"})
	if err != nil {
		t.Fatalf("模組拿掉後要能啟動:%v", err)
	}
	defer l.Close()
	code, out := localReq(t, l.Handler(), "GET", "/api/system/schema-check", testTok+"2", nil)
	res, _ := out["result"].(map[string]any)
	ws, _ := res["warnings"].([]any)
	if code != 200 || len(ws) != 1 || !strings.Contains(ws[0].(string), "widgets") {
		t.Fatalf("schema-check 要回脫離警告:%d %v", code, out)
	}
}

// 結束的順序:先停模組、再關資料庫
func TestShutdownStepsOrder(t *testing.T) {
	var order []string
	shutdownSteps{func() { order = append(order, "modules") }, func() { order = append(order, "store") }}.run()
	if strings.Join(order, ",") != "modules,store" {
		t.Fatal(order)
	}
}

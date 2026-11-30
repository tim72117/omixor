package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"omixor-core/model"
	"omixor-core/moduledb"
)

func testModulePG(t *testing.T) *PG {
	t.Helper()
	p, ok := testPG(t).(*PG)
	if !ok {
		t.Fatal("不是 *PG")
	}
	return p
}

func jiraSet() ModuleMigrationSet {
	return ModuleMigrationSet{Module: "jira", Migrations: []ModuleMigration{
		{Version: 1, Name: "issues", Tables: []string{"omixor_jira_issues"}, SQL: `
create table if not exists omixor_jira_issues (
  org text not null references omixor_orgs (id) on delete cascade,
  id text not null,
  title text not null default '',
  primary key (org, id)
);`},
		{Version: 2, Name: "issues_note", SQL: `
alter table omixor_jira_issues add column if not exists note text;
create index if not exists omixor_jira_issues_title on omixor_jira_issues (title);`},
	}}
}

// ---- 步驟 6:憑證 kind 放寬成格式檢查 ----

func TestValidSecretKind(t *testing.T) {
	for _, k := range []string{"github", "gitlab", "gcp", "jira", "a_b", "ab", "a1", strings.Repeat("a", 32)} {
		if !ValidSecretKind(k) {
			t.Errorf("%q 應合法", k)
		}
	}
	for _, k := range []string{"", "GitHub", "1x", "a", "a-b", "_ab", "a b", "ab\n", strings.Repeat("a", 33)} {
		if ValidSecretKind(k) {
			t.Errorf("%q 不該合法", k)
		}
	}
}

// 資料庫層的檢查約束和 Go 的格式一致(直接 insert 繞過 Go 的檢查)
func TestOrgSecretKindCheckConstraint(t *testing.T) {
	p := testModulePG(t)
	chk(t, p.CreateOrg(model.Org{ID: "o", Name: "o", CreatedAt: model.Now()}))
	c := context.Background()
	ins := func(kind string) error {
		_, err := p.pool.Exec(c, `insert into omixor_org_secrets (org, kind, method, sealed) values ('o', $1, 'x', 'x')`, kind)
		return err
	}
	for _, k := range []string{"github", "jira", "a_b"} {
		chk(t, ins(k))
	}
	for _, k := range []string{"GitHub", "1x", "", "a", "a-b", strings.Repeat("a", 33)} {
		var pe *pgconn.PgError
		if err := ins(k); !errors.As(err, &pe) || pe.Code != "23514" {
			t.Errorf("kind %q 要被檢查約束擋下(23514):%v", k, err)
		}
	}
}

// 已經套過步驟 5(舊的三選一約束、有既有列)的資料庫,步驟 6 換成格式檢查;既有列不受影響;重跑是 no-op
func TestStep6OpensKindsOnExistingDatabase(t *testing.T) {
	p := testModulePG(t)
	chk(t, p.CreateOrg(model.Org{ID: "o", Name: "o", CreatedAt: model.Now()}))
	c := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := p.pool.Exec(c, sql, args...)
		chk(t, err)
	}
	exec(`alter table omixor_org_secrets drop constraint omixor_org_secrets_kind_check`)
	exec(`alter table omixor_org_secrets add constraint omixor_org_secrets_kind_check check (kind = any (array['github','gitlab','gcp']))`)
	for _, k := range []string{"github", "gitlab", "gcp"} {
		exec(`insert into omixor_org_secrets (org, kind, method, sealed) values ('o', $1, 'x', 'x')`, k)
	}
	if _, err := p.pool.Exec(c, `insert into omixor_org_secrets (org, kind, method, sealed) values ('o', 'jira', 'x', 'x')`); err == nil {
		t.Fatal("舊約束應擋 jira")
	}
	exec(`delete from omixor_schema_version where version >= 6`)
	chk(t, runSteps(c, p.root, schemaSteps))
	exec(`insert into omixor_org_secrets (org, kind, method, sealed) values ('o', 'jira', 'x', 'x')`)
	if n := scanInt(t, p.root, `select count(*) from omixor_org_secrets`); n != 4 {
		t.Fatalf("既有列要保留:%d", n)
	}
	if maxVersion(t, p.root) != knownSchemaVersion(schemaSteps) {
		t.Fatal("版本記錄沒補齊")
	}
	exec(`delete from omixor_schema_version where version = 6`)
	chk(t, runSteps(c, p.root, schemaSteps)) // 約束已是新的,步驟冪等
}

// ---- 步驟 7:記錄表 ----

func TestModuleLedgerTableExists(t *testing.T) {
	p := testModulePG(t)
	if !tableExists(t, p.root, moduleMigrationsTable) {
		t.Fatal("全新資料庫要有 omixor_module_migrations")
	}
	if n := scanInt(t, p.root, `select count(*) from omixor_schema_version where version in (6, 7)`); n != 2 {
		t.Fatalf("版本 6、7 要記錄:%d", n)
	}
}

// ---- 驗證(純函式,不碰資料庫) ----

func TestValidateModuleSets(t *testing.T) {
	mk := func(module, sql string) []ModuleMigrationSet {
		return []ModuleMigrationSet{{Module: module, Migrations: []ModuleMigration{{Version: 1, Name: "n", SQL: sql}}}}
	}
	ok := `create table if not exists omixor_jira_a (org text not null references omixor_orgs(id) on delete cascade, id text, primary key (org, id));
create index if not exists omixor_jira_a_idx on omixor_jira_a (id);
alter table omixor_jira_a add column if not exists x text check (x ~ 'a;b');
alter table omixor_jira_a drop constraint if exists omixor_jira_a_x_check;
comment on table omixor_jira_a is 'it''s -- fine';`
	if err := validateModuleSets(mk("jira", ok)); err != nil {
		t.Fatalf("正常的宣告不該被擋:%v", err)
	}
	bad := map[string]struct {
		module, sql string
	}{
		"drop table":       {"jira", `drop table omixor_jira_a`},
		"drop column":      {"jira", `alter table omixor_jira_a drop column x`},
		"drop constraint":  {"jira", `alter table omixor_jira_a drop constraint x`},
		"rename":           {"jira", `alter table omixor_jira_a rename to omixor_jira_b`},
		"alter type":       {"jira", `alter table omixor_jira_a alter column x type int`},
		"truncate":         {"jira", `truncate omixor_jira_a`},
		"delete":           {"jira", `delete from omixor_jira_a`},
		"insert":           {"jira", `insert into omixor_jira_a values (1)`},
		"select":           {"jira", `select 1`},
		"ctas":             {"jira", `create table omixor_jira_a as select * from omixor_users`},
		"wrong prefix":     {"jira", `create table omixor_github_a (id text)`},
		"no prefix":        {"jira", `create table stray (id text)`},
		"core table":       {"org", `create table omixor_org_members (id text)`},
		"alter core":       {"jira", `alter table omixor_issues add column x text`},
		"schema qualified": {"jira", `create table public.omixor_jira_a (id text)`},
		"index on core":    {"jira", `create index omixor_jira_ix on omixor_issues (id)`},
		"index name":       {"jira", `create index ix on omixor_jira_a (id)`},
		"concurrently":     {"jira", `create index concurrently omixor_jira_ix on omixor_jira_a (id)`},
		"fk other":         {"jira", `create table omixor_jira_a (id text references omixor_users(id))`},
		"fk no cascade":    {"jira", `create table omixor_jira_a (org text references omixor_orgs(id))`},
		"fk wrong col":     {"jira", `create table omixor_jira_a (org text references omixor_orgs(name) on delete cascade)`},
		"fk alter":         {"jira", `alter table omixor_jira_a add constraint f foreign key (id) references omixor_issues(id)`},
		"dollar":           {"jira", `create table omixor_jira_a (id text default $$x$$)`},
		"quoted ident":     {"jira", `create table "omixor_jira_A" (id text)`},
		"temp table":       {"jira", `create temp table omixor_jira_a (id text)`},
		"empty":            {"jira", `  -- nothing`},
		"bad module id":    {"Jira", `create table omixor_jira_a (id text)`},
		"unterminated":     {"jira", `create table omixor_jira_a (id text default 'x)`},
	}
	for name, c := range bad {
		if err := validateModuleSets(mk(c.module, c.sql)); err == nil {
			t.Errorf("%s:應被擋下:%s", name, c.sql)
		}
	}
	// 版本、名稱、Tables 一致、前綴衝突
	set := func(ms ...ModuleMigration) []ModuleMigrationSet {
		return []ModuleMigrationSet{{Module: "jira", Migrations: ms}}
	}
	mig := func(v int, name, sql string, tables ...string) ModuleMigration {
		return ModuleMigration{Version: v, Name: name, SQL: sql, Tables: tables}
	}
	create := `create table if not exists omixor_jira_a (id text)`
	for name, sets := range map[string][]ModuleMigrationSet{
		"version 0":      set(mig(0, "n", create)),
		"duplicate":      set(mig(1, "n", create), mig(1, "m", create)),
		"descending":     set(mig(2, "n", create), mig(1, "m", create)),
		"empty name":     set(mig(1, " ", create)),
		"tables differ":  set(mig(1, "n", create, "omixor_jira_b")),
		"same prefix":    {{Module: "a-b", Migrations: nil}, {Module: "a_b", Migrations: nil}},
		"others' prefix": {{Module: "x", Migrations: []ModuleMigration{mig(1, "n", `create table omixor_x_y_t (id text)`)}}, {Module: "x_y"}},
	} {
		if err := validateModuleSets(sets); err == nil {
			t.Errorf("%s:應被擋下", name)
		}
	}
	// 同模組自己的表可以互相參照
	own := `create table omixor_jira_b (id text primary key); create table omixor_jira_c (b text references omixor_jira_b(id))`
	if err := validateModuleSets(mk("jira", own)); err != nil {
		t.Errorf("同模組的外鍵應允許:%v", err)
	}
}

// ---- 執行 ----

func TestRunModuleMigrationsAppliesInOrderAndIsIdempotent(t *testing.T) {
	p := testModulePG(t)
	c := context.Background()
	chk(t, p.RunModuleMigrations(c, []ModuleMigrationSet{jiraSet()}))
	if !tableExists(t, p.root, "omixor_jira_issues") {
		t.Fatal("表沒建出來")
	}
	if n := scanInt(t, p.root, `select count(*) from information_schema.columns where table_name = 'omixor_jira_issues' and column_name = 'note'`); n != 1 {
		t.Fatal("版本 2 的欄位沒加")
	}
	rows, err := p.root.Query(c, `select module, version, name, tables, applied_at from omixor_module_migrations order by version`)
	chk(t, err)
	type rec struct {
		module, name string
		version      int
		tables       []string
	}
	var got []rec
	for rows.Next() {
		var r rec
		var at time.Time
		chk(t, rows.Scan(&r.module, &r.version, &r.name, &r.tables, &at))
		if time.Since(at) > time.Minute {
			t.Errorf("applied_at 不對:%v", at)
		}
		got = append(got, r)
	}
	rows.Close()
	want := []rec{{"jira", "issues", 1, []string{"omixor_jira_issues"}}, {"jira", "issues_note", 2, []string{}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("記錄表:%+v", got)
	}
	// 重跑:不報錯、記錄數不變(SQL 沒變,但版本已記錄就不會再執行)
	chk(t, p.RunModuleMigrations(c, []ModuleMigrationSet{jiraSet()}))
	if n := scanInt(t, p.root, `select count(*) from omixor_module_migrations`); n != 2 {
		t.Fatalf("重跑後記錄數:%d", n)
	}
	// 之後新增版本 3:只套用新的
	s := jiraSet()
	s.Migrations = append(s.Migrations, ModuleMigration{Version: 3, Name: "second", SQL: `create table if not exists omixor_jira_second (id text primary key)`})
	chk(t, p.RunModuleMigrations(c, []ModuleMigrationSet{s}))
	if !tableExists(t, p.root, "omixor_jira_second") || scanInt(t, p.root, `select count(*) from omixor_module_migrations`) != 3 {
		t.Fatal("版本 3 沒套用")
	}
	// 外鍵 on delete cascade:刪組織,模組資料一併刪
	chk(t, p.CreateOrg(model.Org{ID: "o", Name: "o", CreatedAt: model.Now()}))
	_, err = p.pool.Exec(c, `insert into omixor_jira_issues (org, id) values ('o', '1')`)
	chk(t, err)
	chk(t, p.DeleteOrg("o"))
	if n := scanInt(t, p.root, `select count(*) from omixor_jira_issues`); n != 0 {
		t.Fatalf("刪組織要一併刪模組資料:%d", n)
	}
	// 沒有遷移的模組:不報錯
	chk(t, p.RunModuleMigrations(c, []ModuleMigrationSet{{Module: "empty"}}))
}

// 驗證不過:一個遷移都不做(包含同批其他合格的模組)
func TestRunModuleMigrationsRejectsBeforeApplying(t *testing.T) {
	p := testModulePG(t)
	bad := ModuleMigrationSet{Module: "evil", Migrations: []ModuleMigration{{Version: 1, Name: "x", SQL: `create table omixor_other_t (id text)`}}}
	err := p.RunModuleMigrations(context.Background(), []ModuleMigrationSet{jiraSet(), bad})
	if err == nil || !strings.Contains(err.Error(), "evil") {
		t.Fatalf("要擋下並指出模組:%v", err)
	}
	if tableExists(t, p.root, "omixor_jira_issues") || tableExists(t, p.root, "omixor_other_t") {
		t.Fatal("驗證失敗時不該建任何表")
	}
}

// 執行期失敗:錯誤指出模組與版本、該遷移整個回滾(不寫記錄)、之前成功的保留、之後的不執行
func TestRunModuleMigrationsFailureNamesModuleAndVersion(t *testing.T) {
	p := testModulePG(t)
	s := ModuleMigrationSet{Module: "jira", Migrations: []ModuleMigration{
		{Version: 1, Name: "ok", SQL: `create table if not exists omixor_jira_a (id text)`},
		{Version: 2, Name: "boom", SQL: `create table omixor_jira_b (id text); alter table omixor_jira_a add column c int default 1/0`},
		{Version: 3, Name: "after", SQL: `create table omixor_jira_c (id text)`},
	}}
	err := p.RunModuleMigrations(context.Background(), []ModuleMigrationSet{s})
	if err == nil || !strings.Contains(err.Error(), "jira") || !strings.Contains(err.Error(), "2") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("錯誤要含模組、版本、名稱:%v", err)
	}
	if !tableExists(t, p.root, "omixor_jira_a") || tableExists(t, p.root, "omixor_jira_b") || tableExists(t, p.root, "omixor_jira_c") {
		t.Fatal("交易回滾與後續不執行的狀態不對")
	}
	if n := scanInt(t, p.root, `select count(*) from omixor_module_migrations`); n != 1 {
		t.Fatalf("只該有版本 1 的記錄:%d", n)
	}
}

// 兩個連線池同時啟動:每個遷移只套用一次
func TestRunModuleMigrationsConcurrent(t *testing.T) {
	p := testModulePG(t)
	s := ModuleMigrationSet{Module: "jira", Migrations: []ModuleMigration{
		{Version: 1, Name: "a", SQL: `create table if not exists omixor_jira_cnt (n int)`},
	}}
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- p.RunModuleMigrations(context.Background(), []ModuleMigrationSet{s}) }()
	}
	for range 2 {
		chk(t, <-errs)
	}
	if n := scanInt(t, p.root, `select count(*) from omixor_module_migrations`); n != 1 {
		t.Fatalf("記錄數:%d", n)
	}
}

// ---- schema_check 與脫離 / 清除 ----

func TestModuleTablesDoNotBreakSchemaCheck(t *testing.T) {
	p := testModulePG(t)
	c := context.Background()
	chk(t, p.RunModuleMigrations(c, []ModuleMigrationSet{jiraSet()}))
	rep, err := p.CheckSchema()
	chk(t, err)
	if !rep.OK || len(rep.OrphanTables) != 0 || len(rep.Warnings) != 0 {
		t.Fatalf("啟用中的模組表不該影響 schema_check:%+v", rep)
	}
	// 沒登記在記錄表的陌生表照樣報告
	_, err = p.pool.Exec(c, `create table omixor_jira_stray (id text)`)
	chk(t, err)
	rep, err = p.CheckSchema()
	chk(t, err)
	if rep.OK || !reflect.DeepEqual(rep.OrphanTables, []string{"omixor_jira_stray"}) {
		t.Fatalf("沒登記的表要報遺留:%+v", rep)
	}
}

func TestDetachedModulesAndPurge(t *testing.T) {
	p := testModulePG(t)
	c := context.Background()
	other := ModuleMigrationSet{Module: "slack", Migrations: []ModuleMigration{{Version: 1, Name: "m", SQL: `create table if not exists omixor_slack_msgs (id text primary key)`}}}
	chk(t, p.RunModuleMigrations(c, []ModuleMigrationSet{jiraSet(), other}))

	// 兩個都啟用:沒有脫離
	if d, err := p.DetachedModules(c, []string{"jira", "slack"}); err != nil || len(d) != 0 {
		t.Fatalf("%v %v", d, err)
	}
	// 清除:沒 confirm、啟用中、沒登記,都拒絕
	if err := p.PurgeModule(c, "jira", false); err == nil {
		t.Fatal("沒 confirm 要拒絕")
	}
	if err := p.PurgeModule(c, "jira", true); err == nil {
		t.Fatal("啟用中要拒絕")
	}
	if !tableExists(t, p.root, "omixor_jira_issues") {
		t.Fatal("拒絕時不該刪表")
	}

	// jira 不再編譯進去:脫離警告(不是錯誤),表仍在、ok 不受影響
	p.SetActiveModules([]string{"slack"})
	d, err := p.DetachedModules(c, []string{"slack"})
	chk(t, err)
	if len(d) != 1 || d[0].Module != "jira" || d[0].Migrations != 2 || !reflect.DeepEqual(d[0].Tables, []string{"omixor_jira_issues"}) || d[0].LastAppliedAt.IsZero() {
		t.Fatalf("%+v", d)
	}
	rep, err := p.CheckSchema()
	chk(t, err)
	if !rep.OK || len(rep.OrphanTables) != 0 || len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "jira") {
		t.Fatalf("脫離只能是警告:%+v", rep)
	}

	// 清除未登記啟用清單的 store 要拒絕(用新的 PG 值模擬沒登記)
	fresh := &PG{pool: p.pool, root: p.root, modules: &moduleRegistry{}}
	if err := fresh.PurgeModule(c, "jira", true); err == nil {
		t.Fatal("沒登記啟用清單要拒絕")
	}

	// 真的清除:只刪 jira 的表與記錄,slack 不動
	chk(t, p.PurgeModule(c, "jira", true))
	if tableExists(t, p.root, "omixor_jira_issues") || !tableExists(t, p.root, "omixor_slack_msgs") {
		t.Fatal("清除範圍不對")
	}
	if n := scanInt(t, p.root, `select count(*) from omixor_module_migrations where module = 'jira'`); n != 0 {
		t.Fatalf("jira 的記錄要刪光:%d", n)
	}
	if n := scanInt(t, p.root, `select count(*) from omixor_module_migrations where module = 'slack'`); n != 1 {
		t.Fatalf("slack 的記錄要保留:%d", n)
	}
	if err := p.PurgeModule(c, "jira", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("沒有記錄要回 ErrNotFound:%v", err)
	}
	rep, err = p.CheckSchema()
	chk(t, err)
	if !rep.OK || len(rep.Warnings) != 0 {
		t.Fatalf("清除後應乾淨:%+v", rep)
	}
}

// 記錄被竄改成指向核心表:清除拒絕,核心表不能被刪
func TestPurgeRefusesCoreTables(t *testing.T) {
	p := testModulePG(t)
	c := context.Background()
	_, err := p.pool.Exec(c, `insert into omixor_module_migrations (module, version, name, tables) values ('org', 1, 'x', '{omixor_org_members}')`)
	chk(t, err)
	p.SetActiveModules(nil)
	if err := p.PurgeModule(c, "org", true); err == nil {
		t.Fatal("核心表不能被清除")
	}
	if !tableExists(t, p.root, "omixor_org_members") {
		t.Fatal("核心表被刪了")
	}
}

// ---- Lease ----

func TestLease(t *testing.T) {
	p := testModulePG(t)
	c := context.Background()
	rel1, ok, err := p.Lease(c, "job")
	chk(t, err)
	if !ok || rel1 == nil {
		t.Fatal("第一個要拿得到")
	}
	_, ok2, err := p.Lease(c, "job")
	chk(t, err)
	if ok2 {
		t.Fatal("同名租約被持有時不該拿到")
	}
	relOther, okOther, err := p.Lease(c, "other")
	chk(t, err)
	if !okOther {
		t.Fatal("不同名稱互不影響")
	}
	relOther()
	rel1()
	rel1() // 重複釋放是 no-op
	rel3, ok3, err := p.Lease(c, "job")
	chk(t, err)
	if !ok3 {
		t.Fatal("釋放後要拿得到")
	}
	rel3()
	if _, _, err := p.Lease(c, ""); err == nil {
		t.Fatal("空名稱要報錯")
	}
}

// 持有租約的連線被砍掉:鎖由 PostgreSQL 自動釋放
func TestLeaseFreedWhenConnectionDies(t *testing.T) {
	p := testModulePG(t)
	c := context.Background()
	release, ok, err := p.Lease(c, "dies")
	chk(t, err)
	if !ok {
		t.Fatal("拿不到")
	}
	defer release() // 連線已死:解鎖失敗時 release 會丟掉連線(不然連線池 Close 會等它)
	var pid int
	chk(t, p.root.QueryRow(c, `select pid from pg_locks where locktype = 'advisory' and granted and pid <> pg_backend_pid() and database = (select oid from pg_database where datname = current_database()) limit 1`).Scan(&pid))
	var terminated bool
	chk(t, p.root.QueryRow(c, `select pg_terminate_backend($1)`, pid).Scan(&terminated))
	deadline := time.Now().Add(5 * time.Second)
	for {
		rel, ok, err := p.Lease(c, "dies")
		chk(t, err)
		if ok {
			rel()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("連線被砍後鎖應自動釋放")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ---- ModuleDB ----

func TestModuleDB(t *testing.T) {
	p := testModulePG(t)
	c := context.Background()
	chk(t, p.RunModuleMigrations(c, []ModuleMigrationSet{{Module: "kv", Migrations: []ModuleMigration{
		{Version: 1, Name: "kv", SQL: `create table if not exists omixor_kv_items (k text primary key, v int not null)`}}}}))
	db := p.ModuleDB()

	n, err := db.Exec(c, `insert into omixor_kv_items (k, v) values ($1, 1), ($2, 2)`, "a", "b")
	chk(t, err)
	if n != 2 {
		t.Fatalf("affected=%d", n)
	}
	var v int
	chk(t, db.QueryRow(c, `select v from omixor_kv_items where k = $1`, "b").Scan(&v))
	if v != 2 {
		t.Fatalf("v=%d", v)
	}
	if err := db.QueryRow(c, `select v from omixor_kv_items where k = 'zz'`).Scan(&v); !errors.Is(err, ErrNotFound) {
		t.Fatalf("沒有列要 ErrNotFound:%v", err)
	}
	rows, err := db.Query(c, `select k from omixor_kv_items order by k`)
	chk(t, err)
	var ks []string
	for rows.Next() {
		var k string
		chk(t, rows.Scan(&k))
		ks = append(ks, k)
	}
	chk(t, rows.Err())
	rows.Close()
	if !reflect.DeepEqual(ks, []string{"a", "b"}) {
		t.Fatalf("%v", ks)
	}

	// Tx:回錯誤就 rollback;成功就 commit;panic 也 rollback
	boom := errors.New("boom")
	err = db.Tx(c, func(tx moduledb.DB) error {
		if _, err := tx.Exec(c, `insert into omixor_kv_items (k, v) values ('t', 3)`); err != nil {
			return err
		}
		var seen int
		chk(t, tx.QueryRow(c, `select count(*) from omixor_kv_items where k = 't'`).Scan(&seen))
		if seen != 1 {
			t.Error("交易內要看得到自己的寫入")
		}
		return boom
	})
	if !errors.Is(err, boom) || scanInt(t, p.root, `select count(*) from omixor_kv_items where k = 't'`) != 0 {
		t.Fatalf("回錯誤要 rollback:%v", err)
	}
	chk(t, db.Tx(c, func(tx moduledb.DB) error {
		_, err := tx.Exec(c, `insert into omixor_kv_items (k, v) values ('t', 3)`)
		return err
	}))
	if scanInt(t, p.root, `select count(*) from omixor_kv_items where k = 't'`) != 1 {
		t.Fatal("成功要 commit")
	}
	func() {
		defer func() { _ = recover() }()
		_ = db.Tx(c, func(tx moduledb.DB) error {
			_, _ = tx.Exec(c, `insert into omixor_kv_items (k, v) values ('p', 4)`)
			panic("x")
		})
	}()
	if scanInt(t, p.root, `select count(*) from omixor_kv_items where k = 'p'`) != 0 {
		t.Fatal("panic 要 rollback")
	}

	// context 逾時有效
	tc, cancel := context.WithTimeout(c, 100*time.Millisecond)
	defer cancel()
	if _, err := db.Exec(tc, `select pg_sleep(5)`); err == nil {
		t.Fatal("逾時的 context 要讓查詢失敗")
	}
}

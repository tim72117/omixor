package store

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// schema_module_migrations.go 模組(core/module)自己的資料表遷移:記錄表、驗證、執行、脫離(detached)與清除(purge)。
// 使用方式與規則見 MIGRATIONS.md「模組的遷移」。
//
// 執行機制重用核心步驟的那一套(pg_schema_boot.go):同一把 advisory lock(schemaLockKey)、一個遷移一個交易、
// set local lock_timeout、鎖逾時與死鎖退避重試;成功才在同一個交易裡寫記錄表,所以重跑是 no-op。
// 失敗就讓啟動失敗(RunModuleMigrations 回錯誤,訊息含模組與版本),和核心步驟一致:不跳過壞掉的模組繼續跑,
// 因為模組程式預期自己的表存在,半套結構比啟動失敗更難查。要暫時停用某個模組,從編譯進去的模組清單拿掉即可
// (它的表與記錄留在資料庫,schema_check 報「脫離」警告;確定不用再 PurgeModule)。

// moduleMigrationsTable 模組遷移記錄表
const moduleMigrationsTable = "omixor_module_migrations"

// moduleMigrationsLedgerSQL 記錄表的建表語句(全新安裝接在 pgSchema 後面,步驟 7 用同一句)。冪等,只新增表。
//
//	module   模組代號(原樣,例如 "jira");表名前綴用代號的英數部分,非英數換成底線(omixor_<module>_)
//	version  該模組的遷移版本(從 1 遞增);(module, version) 是主鍵,同一個遷移只套用一次
//	name     遷移名稱(給人看)
//	tables   這個遷移建立的資料表;脫離偵測與 PurgeModule 靠它知道哪些表屬於這個模組
const moduleMigrationsLedgerSQL = `
create table if not exists omixor_module_migrations (
  module text not null,
  version integer not null,
  name text not null,
  applied_at timestamp with time zone not null default now(),
  tables text[] not null default '{}'::text[],
  constraint omixor_module_migrations_pkey primary key (module, version)
);
`

// ModuleMigration 模組的一個遷移(core/module 的 Migrations() 轉成這個型別傳進來;store 不 import core/module)
type ModuleMigration struct {
	Version int      // 從 1 開始、嚴格遞增
	Name    string   // 簡短名稱
	SQL     string   // 冪等的 DDL(只能建表、索引、加欄位與約束;規則見 validateModuleSQL)
	Tables  []string // 這個遷移建立的資料表;空 = 由 SQL 推出來;有填就必須和 SQL 建立的表完全一致
}

// ModuleMigrationSet 一個模組的全部遷移
type ModuleMigrationSet struct {
	Module     string
	Migrations []ModuleMigration
}

var (
	moduleIDRe     = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,31}$`)
	nonAlnumRe     = regexp.MustCompile(`[^a-z0-9]`)
	createTableRe  = regexp.MustCompile(`^create table (?:if not exists )?(\w+)`)
	alterTableRe   = regexp.MustCompile(`^alter table (?:if exists )?(?:only )?(\w+)`)
	createIndexRe  = regexp.MustCompile(`^create (?:unique )?index (?:if not exists )?(\w+) on (?:only )?(\w+)`)
	commentOnRe    = regexp.MustCompile(`^comment on (?:table|column) (\w+)`)
	referencesRe   = regexp.MustCompile(`\breferences\s+(\w+)\s*(?:\(\s*(\w+)\s*\))?(\s+on\s+delete\s+cascade\b)?`)
	alterTypeRe    = regexp.MustCompile(`\balter (?:column )?\w+ (?:set data )?type\b`)
	dropAllowedRe  = regexp.MustCompile(`\bdrop constraint if exists\b`)
	forbiddenWords = []string{" rename ", " truncate ", "delete from", " drop column ", " drop table ", " drop index ", " drop schema ", " as select ", " inherits "}
)

// modulePrefix 模組的資料表名前綴:omixor_<代號的英數部分,其他字元換成底線>_
func modulePrefix(module string) string {
	return "omixor_" + nonAlnumRe.ReplaceAllString(module, "_") + "_"
}

// scrubSQL 把註解換成空白、字串常值換成 ”(不然常值裡的分號、引號會干擾分句與檢查);
// 拒絕反斜線、雙引號識別字、錢字號(dollar quoting 可以藏語句)。回傳小寫、空白壓縮後的各語句
func scrubSQL(sql string) ([]string, error) {
	var b strings.Builder
	for i := 0; i < len(sql); {
		switch {
		case strings.HasPrefix(sql[i:], "--"):
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case strings.HasPrefix(sql[i:], "/*"):
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("區塊註解沒有結尾")
			}
			i += end + 4
			b.WriteByte(' ')
		case sql[i] == '\'':
			i++
			for {
				if i >= len(sql) {
					return nil, fmt.Errorf("字串常值沒有結尾")
				}
				if sql[i] == '\'' {
					if i+1 < len(sql) && sql[i+1] == '\'' { // '' 是跳脫的單引號
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteString("''")
		default:
			if c := sql[i]; c == '\\' || c == '"' || c == '$' {
				return nil, fmt.Errorf("不可使用 %q(跳脫字元、引號識別字、dollar quoting 一律不允許)", string(c))
			}
			b.WriteByte(sql[i])
			i++
		}
	}
	var out []string
	for _, stmt := range strings.Split(b.String(), ";") {
		if l := strings.ToLower(strings.Join(strings.Fields(stmt), " ")); l != "" {
			out = append(out, l)
		}
	}
	return out, nil
}

// moduleSQLCheck 驗證一個遷移的 SQL,回傳它建立的資料表。規則(都擋在執行之前):
//   - 只允許:create table、create [unique] index(不可 concurrently)、alter table(只動自己的表)、comment on;
//   - 禁止:drop(只有 drop constraint if exists 例外)、rename、truncate、delete from、改欄位型別、create table as select;
//   - 建立與修改的資料表、索引名稱都要以 omixor_<模組>_ 開頭,且不可是核心表;
//   - 外鍵只能指向 omixor_orgs(id) 且要 on delete cascade(組織刪除時模組資料一併清掉),或同一個模組自己的表。
func moduleSQLCheck(module, sql string, other []string) (created []string, err error) {
	stmts, err := scrubSQL(sql)
	if err != nil {
		return nil, err
	}
	if len(stmts) == 0 {
		return nil, fmt.Errorf("SQL 是空的")
	}
	prefix := modulePrefix(module)
	core := append(coreTableNames(), schemaVersionTable)
	own := func(kind, name string) error {
		if !strings.HasPrefix(name, prefix) || len(name) > 63 {
			return fmt.Errorf("%s %q 的名稱要以 %s 開頭(模組只能動自己的表)", kind, name, prefix)
		}
		if slices.Contains(core, name) {
			return fmt.Errorf("%s %q 是核心表", kind, name)
		}
		for _, o := range other { // 另一個模組的前綴比自己的更長且吻合 = 那是別人的表
			if len(o) > len(prefix) && strings.HasPrefix(name, o) {
				return fmt.Errorf("%s %q 屬於前綴為 %s 的另一個模組", kind, name, o)
			}
		}
		return nil
	}
	for _, l := range stmts {
		padded := " " + l + " "
		for _, w := range forbiddenWords {
			if strings.Contains(padded, w) {
				return nil, fmt.Errorf("不允許的語句(%s):%s", strings.TrimSpace(w), l)
			}
		}
		if strings.Contains(padded, " drop ") && !dropAllowedRe.MatchString(l) {
			return nil, fmt.Errorf("不允許 drop(只有 drop constraint if exists):%s", l)
		}
		if strings.HasPrefix(l, "alter table") && alterTypeRe.MatchString(l) {
			return nil, fmt.Errorf("不允許改欄位型別:%s", l)
		}
		switch {
		case createTableRe.MatchString(l):
			n := createTableRe.FindStringSubmatch(l)[1]
			if err := own("資料表", n); err != nil {
				return nil, err
			}
			created = append(created, n)
		case alterTableRe.MatchString(l):
			if err := own("資料表", alterTableRe.FindStringSubmatch(l)[1]); err != nil {
				return nil, err
			}
		case createIndexRe.MatchString(l):
			m := createIndexRe.FindStringSubmatch(l)
			if strings.Contains(l, " concurrently ") {
				return nil, fmt.Errorf("不可 concurrently(遷移在交易裡執行):%s", l)
			}
			if err := own("索引", m[1]); err != nil {
				return nil, err
			}
			if err := own("資料表", m[2]); err != nil {
				return nil, err
			}
		case commentOnRe.MatchString(l):
			if err := own("資料表", commentOnRe.FindStringSubmatch(l)[1]); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("只允許 create table、create index、alter table、comment on:%s", l)
		}
		for _, m := range referencesRe.FindAllStringSubmatch(l, -1) {
			target, col, cascade := m[1], m[2], m[3] != ""
			switch {
			case target == "omixor_orgs":
				if col != "id" || !cascade {
					return nil, fmt.Errorf("外鍵指向 omixor_orgs 必須是 references omixor_orgs(id) on delete cascade:%s", l)
				}
			case strings.HasPrefix(target, prefix):
			default:
				return nil, fmt.Errorf("外鍵只能指向 omixor_orgs(id) 或同模組的表,不可指向 %s", target)
			}
		}
	}
	return created, nil
}

// validateModuleSets 驗證全部模組的宣告(執行之前整批先過一遍,有任何問題就一個遷移都不做)
func validateModuleSets(sets []ModuleMigrationSet) error {
	prefixes := map[string]string{}
	var all []string
	for _, s := range sets {
		if !moduleIDRe.MatchString(s.Module) {
			return fmt.Errorf("模組代號格式不對(小寫字母開頭、英數與 _ . -、最多 32 字):%q", s.Module)
		}
		pf := modulePrefix(s.Module)
		if prev, dup := prefixes[pf]; dup {
			return fmt.Errorf("模組 %s 與 %s 的資料表前綴(%s)相同", s.Module, prev, pf)
		}
		prefixes[pf] = s.Module
		all = append(all, pf)
	}
	for _, s := range sets {
		pf := modulePrefix(s.Module)
		prev := 0
		for i := range s.Migrations {
			m := &s.Migrations[i]
			where := fmt.Sprintf("模組 %s 的遷移 %d(%s)", s.Module, m.Version, m.Name)
			if m.Version < 1 || m.Version <= prev {
				return fmt.Errorf("%s:版本要從 1 開始、嚴格遞增(前一個是 %d)", where, prev)
			}
			prev = m.Version
			if strings.TrimSpace(m.Name) == "" {
				return fmt.Errorf("%s:名稱不能空", where)
			}
			created, err := moduleSQLCheck(s.Module, m.SQL, slices.DeleteFunc(slices.Clone(all), func(o string) bool { return o == pf }))
			if err != nil {
				return fmt.Errorf("%s:%w", where, err)
			}
			if len(m.Tables) > 0 && !sameStringSet(m.Tables, created) {
				return fmt.Errorf("%s:Tables %v 和 SQL 建立的表 %v 不一致", where, m.Tables, created)
			}
		}
	}
	return nil
}

func sameStringSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	sort.Strings(x)
	sort.Strings(y)
	return slices.Equal(slices.Compact(x), slices.Compact(y))
}

// moduleRegistry 目前編譯進程式的模組代號(RunModuleMigrations 或 SetActiveModules 登記);脫離偵測與 PurgeModule 用
type moduleRegistry struct {
	mu     sync.RWMutex
	known  bool
	active map[string]bool
}

func (r *moduleRegistry) set(ids []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.known, r.active = true, map[string]bool{}
	for _, id := range ids {
		r.active[id] = true
	}
}

// snapshot 回傳啟用中的模組代號(排序);known = false 表示還沒登記過
func (r *moduleRegistry) snapshot() (ids []string, known bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for id := range r.active {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, r.known
}

// SetActiveModules 登記目前編譯進程式的模組代號(RunModuleMigrations 會自動登記;不跑遷移的工具,例如清除用的指令,自己呼叫)。
// 沒登記過時 schema_check 不報脫離警告、PurgeModule 拒絕執行
func (p *PG) SetActiveModules(ids []string) {
	if p.modules != nil {
		p.modules.set(ids)
	}
}

// RunModuleMigrations 依序套用各模組還沒做的遷移(規則見檔頭與 MIGRATIONS.md)。
// 先整批驗證宣告(有問題一個都不做),再逐個遷移執行;失敗回錯誤「模組 X 的資料庫遷移 N(名稱)失敗」,已成功的遷移保留。
// 同時把這些模組代號登記為啟用中。已套用的版本略過,重跑安全
func (p *PG) RunModuleMigrations(c context.Context, sets []ModuleMigrationSet) error {
	if p.root == nil {
		return fmt.Errorf("RunModuleMigrations 不能在批次(Batch)裡呼叫")
	}
	if err := validateModuleSets(sets); err != nil {
		return err
	}
	ids := make([]string, len(sets))
	for i, s := range sets {
		ids[i] = s.Module
	}
	p.SetActiveModules(ids)
	if _, has := c.Deadline(); !has {
		var cancel context.CancelFunc
		c, cancel = context.WithTimeout(c, bootstrapTimeout)
		defer cancel()
	}
	for _, s := range sets {
		if err := runModuleSet(c, p.root, s); err != nil {
			return err
		}
	}
	return nil
}

func runModuleSet(c context.Context, pool *pgxpool.Pool, s ModuleMigrationSet) error {
	applied, err := appliedModuleVersions(c, pool, s.Module)
	if err != nil {
		return err
	}
	if n := len(s.Migrations); n > 0 && len(applied) > 0 {
		if top := slices.Max(applied); top > s.Migrations[n-1].Version {
			warnf("模組 %s 在資料庫的遷移版本 %d 比這版程式已知的 %d 新(可能是部署回滾),略過", s.Module, top, s.Migrations[n-1].Version)
		}
	}
	for _, m := range s.Migrations {
		if slices.Contains(applied, m.Version) {
			continue
		}
		if err := retryLock(c, stepAttempts, stepRetryBackoff, func() error { return applyModuleMigration(c, pool, s.Module, m) }); err != nil {
			return fmt.Errorf("模組 %s 的資料庫遷移 %d(%s)失敗:%w", s.Module, m.Version, m.Name, err)
		}
	}
	return nil
}

func appliedModuleVersions(c context.Context, q schemaQ, module string) ([]int, error) {
	rows, err := q.Query(c, `select version from `+moduleMigrationsTable+` where module = $1`, module)
	if err != nil {
		return nil, fmt.Errorf("讀模組 %s 的遷移記錄失敗:%w", module, err)
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// applyModuleMigration 一個遷移一個交易:拿鎖、重新確認沒做過(別的實例剛做完就略過)、執行、同交易寫記錄表、commit
func applyModuleMigration(c context.Context, pool *pgxpool.Pool, module string, m ModuleMigration) error {
	tx, err := pool.Begin(c)
	if err != nil {
		return err
	}
	defer tx.Rollback(c)
	if err := lockSchema(c, tx, stepLockTimeout.String()); err != nil {
		return err
	}
	var done bool
	if err := tx.QueryRow(c, `select exists (select 1 from `+moduleMigrationsTable+` where module = $1 and version = $2)`, module, m.Version).Scan(&done); err != nil {
		return err
	}
	if done {
		return nil
	}
	if _, err := tx.Exec(c, m.SQL); err != nil {
		return err
	}
	tables, err := moduleSQLCheck(module, m.SQL, nil) // 驗證過了;這裡只是取出建立的表
	if err != nil {
		return err
	}
	if tables == nil {
		tables = []string{}
	}
	if _, err := tx.Exec(c, `insert into `+moduleMigrationsTable+` (module, version, name, tables) values ($1, $2, $3, $4)`, module, m.Version, m.Name, tables); err != nil {
		return fmt.Errorf("寫模組遷移記錄失敗:%w", err)
	}
	return tx.Commit(c)
}

// ---- 脫離(detached)與清除(purge) ----

// DetachedModule 資料庫還留著遷移記錄與資料表、但這版程式已沒有編譯進去的模組
type DetachedModule struct {
	Module        string
	Migrations    int      // 記錄表裡的遷移筆數
	Tables        []string // 它建立的資料表(排序、去重)
	LastAppliedAt time.Time
}

type ledgerRow struct {
	module    string
	tables    []string
	appliedAt time.Time
}

// readLedger 讀記錄表全部的列(依模組、版本排序);記錄表不存在(很舊的資料庫在步驟 7 之前)時回空
func readLedger(c context.Context, q schemaReadQ) ([]ledgerRow, error) {
	var exists bool
	if err := q.QueryRow(c, `select to_regclass($1) is not null`, moduleMigrationsTable).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := q.Query(c, `select module, tables, applied_at from `+moduleMigrationsTable+` order by module, version`)
	if err != nil {
		return nil, fmt.Errorf("讀模組遷移記錄失敗:%w", err)
	}
	defer rows.Close()
	var out []ledgerRow
	for rows.Next() {
		var r ledgerRow
		if err := rows.Scan(&r.module, &r.tables, &r.appliedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DetachedModules 記錄表裡有、但不在 active(目前編譯進程式的模組代號)裡的模組。只回報,不動任何資料
func (p *PG) DetachedModules(c context.Context, active []string) ([]DetachedModule, error) {
	rows, err := readLedger(c, p.pool)
	if err != nil {
		return nil, err
	}
	byMod := map[string]*DetachedModule{}
	var order []string
	for _, r := range rows {
		if slices.Contains(active, r.module) {
			continue
		}
		d, ok := byMod[r.module]
		if !ok {
			d = &DetachedModule{Module: r.module}
			byMod[r.module] = d
			order = append(order, r.module)
		}
		d.Migrations++
		d.Tables = append(d.Tables, r.tables...)
		if r.appliedAt.After(d.LastAppliedAt) {
			d.LastAppliedAt = r.appliedAt
		}
	}
	out := make([]DetachedModule, 0, len(order))
	for _, m := range order {
		d := byMod[m]
		sort.Strings(d.Tables)
		d.Tables = slices.Compact(d.Tables)
		out = append(out, *d)
	}
	return out, nil
}

// ledgerTableSet 記錄表登記的所有模組資料表(啟用與脫離的都算);schema_check 不把它們當遺留表
func (p *PG) ledgerTableSet(c context.Context) (map[string]bool, error) {
	rows, err := readLedger(c, p.pool)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, r := range rows {
		for _, t := range r.tables {
			out[t] = true
		}
	}
	return out, nil
}

// PurgeModule 永久刪除一個已脫離模組的資料:drop 記錄表登記的資料表(含相依的外鍵),並刪掉它的遷移記錄。不可復原。
// 只有 confirm 為 true、且該模組目前不啟用(沒編譯進程式;要先 SetActiveModules 或 RunModuleMigrations 登記過)時才執行;
// 記錄裡的表名必須以該模組的前綴開頭且不是核心表,否則拒絕。記錄表沒有這個模組回錯誤
func (p *PG) PurgeModule(c context.Context, module string, confirm bool) error {
	if !confirm {
		return fmt.Errorf("PurgeModule 會永久刪除模組 %s 的資料表與資料,需明確 confirm", module)
	}
	if p.root == nil {
		return fmt.Errorf("PurgeModule 不能在批次(Batch)裡呼叫")
	}
	active, known := p.modules.snapshot()
	if !known {
		return fmt.Errorf("還沒登記目前啟用的模組(先呼叫 SetActiveModules 或 RunModuleMigrations),不能判斷 %s 是否已脫離", module)
	}
	if slices.Contains(active, module) {
		return fmt.Errorf("模組 %s 目前還在使用,不能清除", module)
	}
	return retryLock(c, stepAttempts, stepRetryBackoff, func() error { return purgeModule(c, p.root, module) })
}

func purgeModule(c context.Context, pool *pgxpool.Pool, module string) error {
	tx, err := pool.Begin(c)
	if err != nil {
		return err
	}
	defer tx.Rollback(c)
	if err := lockSchema(c, tx, stepLockTimeout.String()); err != nil {
		return err
	}
	rows, err := readModuleLedger(c, tx, module)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return fmt.Errorf("記錄表沒有模組 %s 的遷移記錄:%w", module, ErrNotFound)
	}
	prefix, core := modulePrefix(module), append(coreTableNames(), schemaVersionTable)
	var tables []string
	for _, r := range rows {
		tables = append(tables, r.tables...)
	}
	sort.Strings(tables)
	tables = slices.Compact(tables)
	for _, t := range tables {
		if !strings.HasPrefix(t, prefix) || slices.Contains(core, t) {
			return fmt.Errorf("記錄裡的表 %q 不屬於模組 %s(前綴 %s)或是核心表,拒絕清除", t, module, prefix)
		}
	}
	for _, t := range tables {
		if _, err := tx.Exec(c, `drop table if exists `+pgx.Identifier{t}.Sanitize()+` cascade`); err != nil {
			return fmt.Errorf("刪除資料表 %s 失敗:%w", t, err)
		}
	}
	if _, err := tx.Exec(c, `delete from `+moduleMigrationsTable+` where module = $1`, module); err != nil {
		return err
	}
	return tx.Commit(c)
}

func readModuleLedger(c context.Context, q schemaReadQ, module string) ([]ledgerRow, error) {
	all, err := readLedger(c, q)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(r ledgerRow) bool { return r.module != module }), nil
}

// detachedWarnings 給 schema_check 用:脫離的模組轉成警告文字(只提醒,不影響 ok)
func (p *PG) detachedWarnings(c context.Context) ([]string, error) {
	active, known := p.modules.snapshot()
	if !known {
		return nil, nil
	}
	det, err := p.DetachedModules(c, active)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range det {
		out = append(out, fmt.Sprintf("模組 %s 已不在這版程式裡,資料庫還留著它的 %d 筆遷移記錄與資料表 %s(確定不再使用才用 PurgeModule 清除)", d.Module, d.Migrations, strings.Join(d.Tables, "、")))
	}
	return out, nil
}

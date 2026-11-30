package importer_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"omixor-core/consoleimport"
	"omixor-core/consoleimport/importer"
	"omixor-core/model"
	"omixor-core/module"
	_ "omixor-core/modules/facebook"
	"omixor-core/modules/integrations"
	_ "omixor-core/modules/visitors"
	_ "omixor-core/modules/voice"
	"omixor-core/service"
	"omixor-core/store"
	"omixor-core/storetest"
)

// testdata/console 是照舊 console 的寫入格式做的資料夾(組織 o1、o2 在 server 上,gone 不在)。
// 資料庫來源用同一份內容放進舊的表(DDL 抄自舊 console 的 store_pg.go)。

func TestMain(m *testing.M) { storetest.Main(m) }

const attachmentID = "0123456789abcdef0123456789abcdef.png"

type env struct {
	t   *testing.T
	st  *store.PG
	svc *service.Service
	// root 伺服器管理員;member 是 o1 的一般成員;o2admin 只是 o2 的管理員
	root, member, o2admin *model.Principal
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, st: storetest.New(t)}
	if err := module.Migrate(t.Context(), e.st, t.Logf); err != nil {
		t.Fatal(err)
	}
	e.svc = &service.Service{Store: e.st}
	for _, o := range []string{"o1", "o2"} {
		e.must(e.st.CreateOrg(model.Org{ID: o, Name: o, CreatedAt: model.Now()}))
	}
	e.root = e.user("tim@example.com", "admin")
	e.member = e.user("amy@example.com", "member")
	e.o2admin = e.user("bob@example.com", "member")
	e.must(e.st.SaveMember(model.Member{Org: "o1", UserID: e.member.User.ID, Role: "member", AddedAt: model.Now()}))
	e.must(e.st.SaveMember(model.Member{Org: "o2", UserID: e.o2admin.User.ID, Role: "admin", AddedAt: model.Now()}))
	return e
}

func (e *env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) user(email, role string) *model.Principal {
	e.t.Helper()
	e.must(e.st.SaveUser(model.User{ID: service.RandID("u_", 9), Email: email, Name: email, Role: role, CreatedAt: model.Now()}))
	u, err := e.st.UserByEmail(email)
	e.must(err)
	p := &model.Principal{User: *u, Via: model.ViaLocal}
	p.Actor, err = e.svc.SelfActor(p)
	e.must(err)
	return p
}

func (e *env) run(p *model.Principal, data *consoleimport.Data, opt importer.Options) *consoleimport.Report {
	e.t.Helper()
	rep, err := importer.Import(e.t.Context(), e.svc, e.st.ModuleDB(), p, data, opt)
	e.must(err)
	return rep
}

func (e *env) count(query string) int {
	e.t.Helper()
	var n int
	e.must(e.st.ModuleDB().QueryRow(context.Background(), query).Scan(&n))
	return n
}

func fixture(t *testing.T) *consoleimport.Data {
	t.Helper()
	d, err := consoleimport.LoadDir("testdata/console")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// expect 報告裡要有這一筆(分類、來源、內容片段)
func expect(t *testing.T, rep *consoleimport.Report, s consoleimport.Status, source, detail string) {
	t.Helper()
	for _, e := range rep.Entries {
		if e.Status == s && e.Source == source && strings.Contains(e.Detail, detail) {
			return
		}
	}
	var b bytes.Buffer
	rep.Write(&b)
	t.Errorf("report has no %s entry for %q containing %q:\n%s", s, source, detail, b.String())
}

func TestImportFromFolder(t *testing.T) {
	e := newEnv(t)
	data := fixture(t)
	opt := importer.Options{VoiceOrg: "o1"}

	dry := e.run(e.root, data, importer.Options{VoiceOrg: "o1", DryRun: true})
	if n := e.count(`select (select count(*) from omixor_facebook_drafts) + (select count(*) from omixor_voice_jobs) + (select count(*) from omixor_org_integrations)`); n != 0 {
		t.Fatalf("dry run wrote %d rows", n)
	}

	rep := e.run(e.root, data, opt)
	// 試跑和實際執行的報告一樣(內容相同,只差標題)
	if got, want := dry.Count(consoleimport.Imported), rep.Count(consoleimport.Imported); got != want {
		t.Errorf("dry run reported %d imports, real run %d", got, want)
	}
	const fb = "orgs/o1/facebook.json"
	expect(t, rep, consoleimport.Imported, fb, "1 managed page")
	expect(t, rep, consoleimport.Imported, fb, "3 draft(s)")
	expect(t, rep, consoleimport.Skipped, fb+" FD-4", "image not migrated")
	expect(t, rep, consoleimport.Manual, fb+" FD-3", "https://example.com/a.png")
	expect(t, rep, consoleimport.Imported, "voice-jobs.json", "2 finished job(s)")
	expect(t, rep, consoleimport.Skipped, "voice-jobs.json VJ-3", "unfinished job (queued)")
	expect(t, rep, consoleimport.Imported, "voice-settings.json", "narration settings")
	expect(t, rep, consoleimport.Manual, "voice-settings.json", "voice-agent")
	expect(t, rep, consoleimport.Imported, "orgs/o1/visitors.json", "https://site.example.com")
	expect(t, rep, consoleimport.Imported, "orgs/o1/github.json", "1 GitHub")
	expect(t, rep, consoleimport.Skipped, "orgs/o1/github.json", "not a repo")
	expect(t, rep, consoleimport.Imported, "orgs/o1/gitlab.json", "1 GitLab")
	// 沒有 GCP 金鑰、專案也不在 OMIXOR_GCP_PROJECTS:不匯入(才能之後重跑)
	expect(t, rep, consoleimport.Manual, "orgs/o1/gcp.json", "acme-prod-1")
	if _, err := e.st.GetOrgDoc("o1", "gcp"); err == nil {
		t.Error("GCP settings saved without a usable project")
	}
	expect(t, rep, consoleimport.Imported, "attachments", "1 image")
	expect(t, rep, consoleimport.Manual, "orgs/o1/issues.json", "omixor issues import")
	expect(t, rep, consoleimport.Manual, "orgs/o1/connections.json", "credential")
	expect(t, rep, consoleimport.Skipped, "orgs/o1/agent-runner.json", "does not run agents")
	expect(t, rep, consoleimport.Skipped, "orgs/o2/facebook.json", "not the expected JSON")
	expect(t, rep, consoleimport.Skipped, "orgs/gone", "no such organization")
	expect(t, rep, consoleimport.Skipped, "orgs.json", "selected")
	expect(t, rep, consoleimport.Manual, "auth.json", "sign-in")
	expect(t, rep, consoleimport.Manual, "secrets", "never migrated")

	checkImported(t, e)

	// 重跑:什麼都不再寫
	again := e.run(e.root, data, opt)
	if n := again.Count(consoleimport.Imported); n != 0 {
		var b bytes.Buffer
		again.Write(&b)
		t.Errorf("second run imported %d items:\n%s", n, b.String())
	}
	expect(t, again, consoleimport.Skipped, fb, "3 draft(s) already imported")
	expect(t, again, consoleimport.Skipped, "voice-jobs.json", "2 job(s) already imported")
	checkImported(t, e)
}

// checkImported 匯入後從各模組的 API 讀得到,狀態與欄位正確
func checkImported(t *testing.T, e *env) {
	t.Helper()
	rows, err := e.st.ModuleDB().Query(t.Context(), `select org, text, state, graph_post_id, source, created_by <> '', published_by <> '', scheduled_at is not null from omixor_facebook_drafts order by created_at`)
	e.must(err)
	defer rows.Close()
	var got []string
	for rows.Next() {
		var org, text, state, post, source string
		var by, pubBy, sched bool
		e.must(rows.Scan(&org, &text, &state, &post, &source, &by, &pubBy, &sched))
		if org != "o1" || !by {
			t.Errorf("draft %q: org %s, has author %v", text, org, by)
		}
		got = append(got, strings.Join([]string{text, state, post, source, map[bool]string{true: "sched"}[sched], map[bool]string{true: "pubby"}[pubBy]}, "|"))
	}
	want := []string{"plain draft|draft|||sched|", "already out|published|111_800|||pubby", "scheduled one|scheduled|111_900|doc:DOC-3|sched|"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("drafts:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if n := e.count(`select count(*) from omixor_voice_jobs where org = 'o1' and state = 'published' and published_at is not null
		and result->'audio'->0->>'url' = 'https://storage.googleapis.com/shuttle-voice/launch/ab12cd34ef56.mp3' and message like '%VJ-1%'`); n != 1 {
		t.Errorf("published voice job not imported as expected (%d)", n)
	}
	if n := e.count(`select count(*) from omixor_voice_jobs where state = 'cancelled' and script = '(all scripts)' and options->>'legacyId' = 'VJ-2'`); n != 1 {
		t.Errorf("nothingToDo voice job not imported as cancelled (%d)", n)
	}
	if n := e.count(`select count(*) from omixor_voice_jobs`); n != 2 {
		t.Errorf("voice jobs: %d", n)
	}
	for kind, want := range map[string]string{
		"facebook": `"apiVersion": "v23.0"`,
		"visitors": `"baseUrl": "https://site.example.com"`,
		"voice":    `"isProduction": false`,
		"github":   `acme/web`,
		"gitlab":   `https://gitlab.example.com`,
	} {
		doc, err := e.st.GetOrgDoc("o1", kind)
		if err != nil {
			t.Errorf("%s settings: %v", kind, err)
		} else if !strings.Contains(compact(t, string(doc.Data)), strings.ReplaceAll(want, `": `, `":`)) {
			t.Errorf("%s settings: %s", kind, doc.Data)
		}
	}
	if _, _, err := e.svc.GetAttachment(e.root, "o1", attachmentID); err != nil {
		t.Error("attachment:", err)
	}
}

func compact(t *testing.T, s string) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(s)); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// 已經在 server 上設定過的不覆蓋
func TestImportKeepsExistingSettings(t *testing.T) {
	e := newEnv(t)
	_, err := integrations.For(e.svc).ImportGitHubSettings(e.root, "o1", integrations.GitHubImport{Repos: []string{"acme/kept"}})
	e.must(err)
	rep := e.run(e.root, fixture(t), importer.Options{Org: "o1"})
	expect(t, rep, consoleimport.Skipped, "orgs/o1/github.json", "already has")
	doc, err := e.st.GetOrgDoc("o1", "github")
	e.must(err)
	if !strings.Contains(string(doc.Data), "acme/kept") || strings.Contains(string(doc.Data), "acme/web") {
		t.Errorf("settings were overwritten: %s", doc.Data)
	}
	// 沒指定 -voice-org:旁白資料不匯入,要人指定
	expect(t, rep, consoleimport.Manual, "voice-jobs.json", "-voice-org")
	if n := e.count(`select count(*) from omixor_voice_jobs`); n != 0 {
		t.Errorf("voice jobs imported without -voice-org: %d", n)
	}
}

// 授權:只有組織管理員能匯入那個組織;指定不能管理的組織整個拒絕
func TestImportAuthorization(t *testing.T) {
	e := newEnv(t)
	data := fixture(t)
	rep := e.run(e.member, data, importer.Options{})
	expect(t, rep, consoleimport.Skipped, "orgs/o1", "not an admin")
	rep = e.run(e.o2admin, data, importer.Options{})
	expect(t, rep, consoleimport.Skipped, "orgs/o1", "not an admin")
	if n := e.count(`select (select count(*) from omixor_facebook_drafts) + (select count(*) from omixor_org_integrations) + (select count(*) from omixor_attachments)`); n != 0 {
		t.Errorf("non-admin wrote %d rows", n)
	}
	for _, opt := range []importer.Options{{Org: "o1"}, {VoiceOrg: "o1"}, {VoiceOrg: "nope"}} {
		if _, err := importer.Import(t.Context(), e.svc, e.st.ModuleDB(), e.o2admin, data, opt); service.Code(err) < 400 {
			t.Errorf("%+v: expected an authorization error, got %v", opt, err)
		}
	}
}

// oldTables 舊 console 在資料庫裡自己的表
const oldTables = `
create table omixor_documents (path text primary key, data jsonb not null, updated_at timestamptz not null default now());
create table omixor_secrets (account text primary key, nonce bytea not null, ciphertext bytea not null, updated_at timestamptz not null default now());
create table omixor_sessions (token_hash text primary key, user_json jsonb not null, expires_at timestamptz not null, created_at timestamptz not null default now());
create table omixor_activity (seq bigserial primary key, id text not null unique, at timestamptz not null, item jsonb not null);
create table omixor_state (name text primary key, data jsonb not null, updated_at timestamptz not null default now());
create table omixor_files (path text primary key, data bytea not null, created_at timestamptz not null default now());
insert into omixor_secrets (account, nonce, ciphertext) values ('o1:site:token', '\x00', '\x00');
insert into omixor_activity (id, at, item) values ('a1', now(), '{}');
insert into omixor_state (name, data) values ('alerts', '[]');
`

func TestImportFromDatabase(t *testing.T) {
	e := newEnv(t)
	db := e.st.ModuleDB()
	empty, err := consoleimport.LoadDB(t.Context(), db)
	e.must(err)
	if !empty.Empty() {
		t.Fatal("a database without the old tables should load nothing")
	}
	for _, q := range strings.Split(oldTables, ";") {
		if strings.TrimSpace(q) != "" {
			_, err := db.Exec(t.Context(), q)
			e.must(err)
		}
	}
	for path, b := range fixture(t).Docs {
		if path == "orgs/o2/facebook.json" { // jsonb 放不進壞掉的 JSON
			continue
		}
		_, err := db.Exec(t.Context(), `insert into omixor_documents (path, data) values ($1, $2::jsonb)`, path, string(b))
		e.must(err)
	}
	img, err := os.ReadFile("testdata/console/orgs/o1/attachments/" + attachmentID)
	e.must(err)
	_, err = db.Exec(t.Context(), `insert into omixor_files (path, data) values ($1, $2)`, "orgs/o1/attachments/"+attachmentID, img)
	e.must(err)

	data, err := consoleimport.LoadDB(t.Context(), db)
	e.must(err)
	rep := e.run(e.root, data, importer.Options{VoiceOrg: "o1"})
	expect(t, rep, consoleimport.Manual, "secrets", "1 stored in omixor_secrets")
	expect(t, rep, consoleimport.Skipped, "omixor_activity", "1 activity item")
	expect(t, rep, consoleimport.Skipped, "omixor_state", "1 saved state")
	checkImported(t, e)
	// 來源原樣留著
	if n := e.count(`select (select count(*) from omixor_documents) + (select count(*) from omixor_files) + (select count(*) from omixor_secrets) + (select count(*) from omixor_activity) + (select count(*) from omixor_state)`); n != len(data.Docs)+4 {
		t.Errorf("source tables changed: %d rows", n)
	}
}

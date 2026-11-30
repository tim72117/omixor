package integrations_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/modules/integrations"
	"omixor-core/orgcreds"
	"omixor-core/secretbox"
	"omixor-core/store"
)

// 組織整合憑證(P1):加密存放、write-only、驗證後才存、只有組織管理員寫、金鑰輪替

const tok = "ghp_SECRETtokenVALUE0123456789abcdef"

func key(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func mustBox(t *testing.T, active []byte, old ...[]byte) secretbox.Box {
	t.Helper()
	b, err := secretbox.NewAES(active, old...)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeVerifier 記下收到的憑證;err 不是 nil 就驗證失敗
type fakeVerifier struct {
	id    integrations.Identity
	err   error
	calls int
	got   string
}

func (f *fakeVerifier) verify(_ context.Context, _ orgcreds.VerifyEnv, c integrations.Cred) (integrations.Identity, error) {
	f.calls++
	f.got = c.Secret
	return f.id, f.err
}

type secEnv struct {
	svc                    *integrations.Service
	cred                   *orgcreds.Service // 憑證的服務層(核心的 orgcreds;驗證換成 fv)
	st                     *store.PG
	box                    secretbox.Box
	fv                     *fakeVerifier
	boss, alice, carol, ag *model.Principal // carol 是 o2 的管理員;ag 是 o1 的角色憑證
}

func newSecEnv(t *testing.T) *secEnv {
	t.Helper()
	svc, st, boss, alice, _ := chainEnv(t)
	now := model.Now()
	_ = st.CreateOrg(model.Org{ID: "o2", Name: "組織二", CreatedAt: now})
	_ = st.SaveUser(model.User{ID: "u9", Email: "carol@x", Role: "member", CreatedAt: now})
	_ = st.SaveMember(model.Member{Org: "o2", UserID: "u9", Email: "carol@x", Role: "admin", AddedAt: now})
	e := &secEnv{svc: svc, st: st, box: mustBox(t, key(1)), boss: boss, alice: alice,
		carol: &model.Principal{User: model.User{ID: "u9", Email: "carol@x", Role: "member"}},
		ag:    &model.Principal{Agent: &model.AgentIdentity{Org: "o1", AgentID: "cto"}, Via: model.ViaAgentCredential},
		fv:    &fakeVerifier{id: integrations.Identity{Account: "octocat", Scopes: []string{"repo"}}}}
	svc.Svc.Secrets = e.box
	e.cred = orgcreds.New(svc.Svc)
	e.cred.Verifiers = map[string]orgcreds.VerifyFunc{"github": e.fv.verify, "gitlab": e.fv.verify, "gcp": e.fv.verify}
	return e
}

func (e *secEnv) set(p *model.Principal, org, kind, token string) (*orgcreds.CredentialView, error) {
	return e.cred.SetCredential(context.Background(), p, org, kind, orgcreds.CredentialInput{Token: token})
}

const saJSON = `{"type":"service_account","client_email":"ops@proj.iam.gserviceaccount.com","private_key":"-----BEGIN PRIVATE KEY-----\nSECRETKEYMATERIAL\n-----END PRIVATE KEY-----\n","project_id":"proj"}`

// noSecret 任何輸出(JSON、錯誤文字、稽核)都不能含機密
func noSecret(t *testing.T, what string, v any, secrets ...string) {
	t.Helper()
	var s string
	switch x := v.(type) {
	case error:
		s = x.Error()
	case string:
		s = x
	default:
		b, _ := json.Marshal(v)
		s = string(b) + fmt.Sprintf("%v %+v %#v", v, v, v)
	}
	for _, sec := range secrets {
		if strings.Contains(s, sec) {
			t.Fatalf("%s 含有機密:%s", what, s)
		}
	}
}

func TestCredentialSetIsAdminOnly(t *testing.T) {
	e := newSecEnv(t)
	for name, p := range map[string]*model.Principal{"成員": e.alice, "別的組織管理員": e.carol, "角色憑證": e.ag} {
		_, err := e.set(p, "o1", "github", tok)
		if code(err) != 403 {
			t.Errorf("%s 設定應 403:%v", name, err)
		}
		if _, err := e.cred.DeleteCredential(p, "o1", "github"); code(err) != 403 {
			t.Errorf("%s 刪除應 403:%v", name, err)
		}
		if _, err := e.cred.TestCredential(context.Background(), p, "o1", "github"); code(err) != 403 {
			t.Errorf("%s 測試應 403:%v", name, err)
		}
	}
	oauth := *e.boss
	oauth.Via = model.ViaOAuth
	if _, err := e.set(&oauth, "o1", "github", tok); code(err) != 403 {
		t.Errorf("OAuth 連線應 403:%v", err)
	}
	if e.fv.calls != 0 {
		t.Error("沒權限的請求不該連平台")
	}
	if _, err := e.set(e.boss, "o1", "github", tok); err != nil {
		t.Fatal(err)
	}
}

func TestCredentialWriteOnly(t *testing.T) {
	e := newSecEnv(t)
	v, err := e.set(e.boss, "o1", "github", tok)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Configured || v.Account != "octocat" || v.Hint != "cdef" || v.CheckedAt == nil || v.Method != "pat" || e.fv.got != tok {
		t.Fatalf("%+v", v)
	}
	noSecret(t, "設定的回應", v, tok)

	// 成員讀得到狀態,全部種類都列(前三個是平台,後三個是 OAuth 應用程式)、沒設定的 configured = false;任何輸出都沒有 token
	l, err := e.cred.ListCredentials(e.alice, "o1")
	if err != nil || len(l) != 6 || l[0].Kind != "github" || !l[0].Configured || l[1].Configured || l[2].Configured {
		t.Fatalf("%+v %v", l, err)
	}
	noSecret(t, "列表", l, tok)
	if _, err := e.cred.ListCredentials(e.carol, "o1"); code(err) != 403 {
		t.Errorf("別的組織成員不能讀狀態:%v", err)
	}
	l2, _ := e.cred.ListCredentials(e.carol, "o2")
	if l2[0].Configured {
		t.Error("o2 沒設定")
	}

	// 資料庫裡是密文(v2),不含明文;稽核有記錄但沒有 token
	row, err := e.st.GetOrgSecret("o1", "github")
	if err != nil || !strings.HasPrefix(row.Sealed, "v2:") || strings.Contains(row.Sealed, tok) || row.KeyID != secretbox.KeyID(key(1)) {
		t.Fatalf("%+v %v", row, err)
	}
	au, _ := e.st.ListAudit(50)
	found := false
	for _, a := range au {
		b, _ := json.Marshal(a)
		noSecret(t, "稽核", string(b), tok)
		found = found || a.Action == "integration.credential.set"
	}
	if !found {
		t.Error("沒有稽核紀錄")
	}

	// 後端用 StoreSource 才拿得回來
	c, err := integrations.StoreSource{Store: e.st, Box: e.box}.Token(context.Background(), "o1", "github")
	if err != nil || c.Secret != tok || c.Method != "pat" {
		t.Fatalf("%v %v", c, err)
	}
	_, err = integrations.StoreSource{Store: e.st, Box: e.box}.Token(context.Background(), "o1", "gitlab")
	if !errors.Is(err, integrations.ErrNoCredential) {
		t.Errorf("沒設定:%v", err)
	}
}

func TestCredCannotLeakByFormatting(t *testing.T) {
	c := integrations.Cred{Kind: "github", Method: "pat", Secret: tok}
	in := orgcreds.CredentialInput{Token: tok, ServiceAccountJSON: json.RawMessage(saJSON)}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "cred", c)
	b, _ := json.Marshal(c)
	for _, s := range []string{fmt.Sprint(c), fmt.Sprintf("%+v %#v", c, c), string(b), buf.String(), fmt.Sprint(in), fmt.Sprintf("%+v %#v", in, in)} {
		if strings.Contains(s, tok) || strings.Contains(s, "SECRETKEYMATERIAL") {
			t.Fatalf("洩漏:%s", s)
		}
	}
}

func TestCredentialVerifyFailureSavesNothing(t *testing.T) {
	e := newSecEnv(t)
	e.fv.err = integrations.Rejected("GitHub", "HTTP 401")
	_, err := e.set(e.boss, "o1", "github", tok)
	if code(err) != 400 {
		t.Fatalf("驗證不過應 400:%v", err)
	}
	noSecret(t, "錯誤", err, tok)
	if _, err := e.st.GetOrgSecret("o1", "github"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("驗證不過不該存:%v", err)
	}
	if au, _ := e.st.ListAudit(10); len(au) != 0 {
		t.Errorf("沒存成就不該有 set 稽核:%+v", au)
	}
	// 平台連不上(不是憑證的錯):502,同樣不存;訊息不含 token
	e.fv.err = fmt.Errorf("dial tcp: Get \"https://x/?access_token=%s\": boom", tok)
	_, err = e.set(e.boss, "o1", "github", tok)
	if code(err) != 502 {
		t.Fatalf("%v", err)
	}
	noSecret(t, "錯誤", err, tok)
}

func TestCredentialNeedsKey(t *testing.T) {
	e := newSecEnv(t)
	e.svc.Svc.Secrets = nil
	_, err := e.set(e.boss, "o1", "github", tok)
	if code(err) != 503 || !strings.Contains(err.Error(), "OMIXOR_SECRET_KEY") {
		t.Fatalf("%v", err)
	}
	if e.fv.calls != 0 {
		t.Error("沒有金鑰就不該把 token 送去平台")
	}
	if _, err := e.st.GetOrgSecret("o1", "github"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("沒有金鑰不該存", err)
	}
	// 沒有金鑰時狀態仍讀得到(全部未設定)
	if l, err := e.cred.ListCredentials(e.alice, "o1"); err != nil || l[0].Configured {
		t.Fatalf("%+v %v", l, err)
	}
	// 純明文箱子(沒設金鑰時 FromConfig 的結果)也不行:v2 不允許明文
	e.svc.Svc.Secrets = secretbox.NewPlain()
	if _, err := e.set(e.boss, "o1", "github", tok); err == nil {
		t.Fatal("明文箱子不該存")
	}
	if _, err := e.st.GetOrgSecret("o1", "github"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("不該存", err)
	}
}

func TestCredentialInputValidation(t *testing.T) {
	e := newSecEnv(t)
	ctx := context.Background()
	long := strings.Repeat("a", 2000)
	cases := []struct {
		name, kind string
		in         orgcreds.CredentialInput
	}{
		{"空 token", "github", orgcreds.CredentialInput{Token: "  "}},
		{"中間有空白", "github", orgcreds.CredentialInput{Token: "ghp_abc def"}},
		{"換行", "github", orgcreds.CredentialInput{Token: "ghp_abc\nSECRETLINE"}},
		{"太長", "gitlab", orgcreds.CredentialInput{Token: long}},
		{"method 不對", "github", orgcreds.CredentialInput{Method: "oauth", Token: tok}},
		{"github 帶服務帳戶", "github", orgcreds.CredentialInput{Token: tok, ServiceAccountJSON: json.RawMessage(saJSON)}},
		{"gcp 帶 token", "gcp", orgcreds.CredentialInput{Token: tok}},
		{"gcp 空", "gcp", orgcreds.CredentialInput{}},
		{"gcp 不是 JSON", "gcp", orgcreds.CredentialInput{ServiceAccountJSON: json.RawMessage(`"SECRETKEYMATERIAL not json"`)}},
		{"gcp 不是服務帳戶", "gcp", orgcreds.CredentialInput{ServiceAccountJSON: json.RawMessage(`{"type":"authorized_user","client_email":"a@b","private_key":"SECRETKEYMATERIAL"}`)}},
		{"gcp 缺 private_key", "gcp", orgcreds.CredentialInput{ServiceAccountJSON: json.RawMessage(`{"type":"service_account","client_email":"a@b"}`)}},
		{"kind 不認得", "slack", orgcreds.CredentialInput{Token: tok}},
	}
	for _, c := range cases {
		_, err := e.cred.SetCredential(ctx, e.boss, "o1", c.kind, c.in)
		if code(err) != 400 {
			t.Errorf("%s 應 400:%v", c.name, err)
			continue
		}
		noSecret(t, c.name+" 的錯誤", err, tok, "SECRETKEYMATERIAL", "SECRETLINE", long)
	}
	if e.fv.calls != 0 {
		t.Error("格式不對不該連平台")
	}
	// 服務帳戶:JSON 物件或字串都收;提示與帳號是 client_email
	for _, raw := range []string{saJSON, fmt.Sprintf("%q", saJSON)} {
		v, err := e.cred.SetCredential(ctx, e.boss, "o1", "gcp", orgcreds.CredentialInput{ServiceAccountJSON: json.RawMessage(raw)})
		if err != nil || v.Method != "service_account" || v.Hint != "ops@proj.iam.gserviceaccount.com" || v.Account == "" {
			t.Fatalf("%+v %v", v, err)
		}
		noSecret(t, "gcp 回應", v, "SECRETKEYMATERIAL")
	}
	if !strings.Contains(e.fv.got, "SECRETKEYMATERIAL") {
		t.Error("驗證要收到完整的服務帳戶 JSON")
	}
}

func TestCredentialShortTokenHasNoHint(t *testing.T) {
	e := newSecEnv(t)
	v, err := e.set(e.boss, "o1", "gitlab", "glpat-short")
	if err != nil || v.Hint != "" {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestCredentialDelete(t *testing.T) {
	e := newSecEnv(t)
	if _, err := e.cred.DeleteCredential(e.boss, "o1", "github"); code(err) != 404 {
		t.Fatalf("沒設定過 404:%v", err)
	}
	_, _ = e.set(e.boss, "o1", "github", tok)
	_, _ = e.set(e.boss, "o1", "gitlab", tok)
	_, _ = e.set(e.carol, "o2", "github", tok)
	if _, err := e.cred.DeleteCredential(e.boss, "o1", "github"); err != nil {
		t.Fatal(err)
	}
	l, _ := e.cred.ListCredentials(e.boss, "o1")
	if l[0].Configured || !l[1].Configured {
		t.Fatalf("只該刪 github:%+v", l)
	}
	if l, _ := e.cred.ListCredentials(e.carol, "o2"); !l[0].Configured {
		t.Fatal("別的組織不受影響")
	}
	if _, err := e.cred.DeleteCredential(e.carol, "o1", "gitlab"); code(err) != 403 {
		t.Fatalf("別組織管理員不能刪:%v", err)
	}
	au, _ := e.st.ListAudit(50)
	var del bool
	for _, a := range au {
		del = del || a.Action == "integration.credential.delete"
	}
	if !del {
		t.Error("刪除要有稽核")
	}
}

func TestCredentialTestEndpoint(t *testing.T) {
	e := newSecEnv(t)
	ctx := context.Background()
	if _, err := e.cred.TestCredential(ctx, e.boss, "o1", "github"); code(err) != 404 {
		t.Fatalf("沒設定過 404:%v", err)
	}
	clock := time.Date(2026, 11, 28, 1, 0, 0, 0, time.UTC)
	e.svc.Svc.Now = func() time.Time { return clock }
	_, _ = e.set(e.boss, "o1", "github", tok)
	first, _ := e.st.GetOrgSecret("o1", "github")

	// 失敗:checkError 是原因(不含 token),checkedAt 更新,帳號、密文不動
	clock = clock.Add(time.Hour)
	e.fv.err = integrations.Rejected("GitHub", "HTTP 401")
	v, err := e.cred.TestCredential(ctx, e.boss, "o1", "github")
	if err != nil || !strings.Contains(v.CheckError, "rejected") || !v.CheckedAt.Time.Equal(clock) || v.Account != "octocat" {
		t.Fatalf("%+v %v", v, err)
	}
	noSecret(t, "測試回應", v, tok)
	row, _ := e.st.GetOrgSecret("o1", "github")
	if row.Sealed != first.Sealed || row.CheckError == "" {
		t.Fatalf("%+v", row)
	}

	// 成功:checkError 清掉、帳號與範圍更新
	clock = clock.Add(time.Hour)
	e.fv.err, e.fv.id = nil, integrations.Identity{Account: "renamed", Scopes: []string{"repo", "read:org"}}
	v, err = e.cred.TestCredential(ctx, e.boss, "o1", "github")
	if err != nil || v.CheckError != "" || v.Account != "renamed" || len(v.Scopes) != 2 || !v.CheckedAt.Time.Equal(clock) {
		t.Fatalf("%+v %v", v, err)
	}
	if e.fv.got != tok {
		t.Error("測試要用存起來的憑證")
	}
}

// 密文綁組織與 kind:把別人的密文複製到自己的列,解不開
func TestCredentialCiphertextBoundToOrgAndKind(t *testing.T) {
	e := newSecEnv(t)
	_, _ = e.set(e.boss, "o1", "github", tok)
	row, _ := e.st.GetOrgSecret("o1", "github")
	for _, dst := range []struct{ org, kind string }{{"o2", "github"}, {"o1", "gitlab"}} {
		moved := *row
		moved.Org, moved.Kind = dst.org, dst.kind
		if err := e.st.SaveOrgSecret(moved); err != nil {
			t.Fatal(err)
		}
		_, err := integrations.StoreSource{Store: e.st, Box: e.box}.Token(context.Background(), dst.org, dst.kind)
		if err == nil {
			t.Fatalf("搬到 %s/%s 不該解得開", dst.org, dst.kind)
		}
		noSecret(t, "錯誤", err, tok, row.Sealed)
	}
	// 沒有金鑰一律 503
	if _, err := (integrations.StoreSource{Store: e.st}).Token(context.Background(), "o1", "github"); code(err) != 503 {
		t.Fatalf("%v", err)
	}
}

func TestCredentialKeyRotationReseal(t *testing.T) {
	e := newSecEnv(t)
	_, _ = e.set(e.boss, "o1", "github", tok)
	_, _ = e.set(e.boss, "o1", "gitlab", "glpat-0123456789abcdef")
	_, _ = e.set(e.carol, "o2", "github", tok)
	oldRow, _ := e.st.GetOrgSecret("o1", "github")

	// 換金鑰:新的是 active、舊的放進舊金鑰 → 還讀得到
	rot := mustBox(t, key(2), key(1))
	src := integrations.StoreSource{Store: e.st, Box: rot}
	if c, err := src.Token(context.Background(), "o1", "github"); err != nil || c.Secret != tok {
		t.Fatalf("舊金鑰要還讀得到:%v %v", c, err)
	}
	stats, err := orgcreds.ResealSecrets(e.st, rot)
	if err != nil || stats.Total != 3 || stats.Resealed != 3 || len(stats.Failed) != 0 {
		t.Fatalf("%+v %v", stats, err)
	}
	row, _ := e.st.GetOrgSecret("o1", "github")
	if row.Sealed == oldRow.Sealed || row.KeyID != secretbox.KeyID(key(2)) || secretbox.SealedKeyID(row.Sealed) != row.KeyID || row.Hint != oldRow.Hint || row.Account != oldRow.Account {
		t.Fatalf("%+v", row)
	}
	// 之後只用新金鑰就夠了
	only := integrations.StoreSource{Store: e.st, Box: mustBox(t, key(2))}
	for _, c := range [][2]string{{"o1", "github"}, {"o1", "gitlab"}, {"o2", "github"}} {
		if _, err := only.Token(context.Background(), c[0], c[1]); err != nil {
			t.Fatalf("%v 只用新金鑰讀不到:%v", c, err)
		}
	}
	// 再跑一次:沒有要換的
	if stats, _ := orgcreds.ResealSecrets(e.st, rot); stats.Resealed != 0 || stats.Total != 3 {
		t.Fatalf("%+v", stats)
	}
	// 缺舊金鑰:列為失敗、不中斷、資料不動
	_, _ = e.cred.SetCredential(context.Background(), e.boss, "o1", "gcp", orgcreds.CredentialInput{ServiceAccountJSON: json.RawMessage(saJSON)})
	third := mustBox(t, key(3))
	stats, err = orgcreds.ResealSecrets(e.st, third)
	if err != nil || len(stats.Failed) != 4 || stats.Resealed != 0 {
		t.Fatalf("%+v %v", stats, err)
	}
	for _, f := range stats.Failed {
		noSecret(t, "失敗清單", f, tok)
	}
	if _, err := orgcreds.ResealSecrets(e.st, nil); code(err) != 503 {
		t.Fatalf("沒金鑰要 503:%v", err)
	}
}

// 這個模組登記的憑證種類:順序是列表的順序;gcp 的 method 是 service_account
func TestModuleRegistersCredentialKinds(t *testing.T) {
	var got []string
	for _, k := range orgcreds.Kinds() {
		got = append(got, k.ID+":"+strings.Join(k.Methods, ","))
	}
	if want := "github:pat gitlab:pat gcp:service_account github_app:client_secret gitlab_app:client_secret gcp_app:client_secret"; strings.Join(got, " ") != want {
		t.Fatalf("%v", got)
	}
}

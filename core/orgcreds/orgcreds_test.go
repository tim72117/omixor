package orgcreds_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"omixor-core/api"
	"omixor-core/client"
	"omixor-core/model"
	"omixor-core/orgcreds"
	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
	"omixor-core/storetest"
)

// 核心的組織憑證機制:用一個假的種類 testkind 走完整條 HTTP API(這個套件沒有 import 任何平台模組,證明機制不依賴特定模組)

const (
	secret   = "tk_SECRETVALUE_0123456789abcdef"
	credBase = "/api/orgs/o1/integrations/credentials"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func box(t *testing.T, active []byte, old ...[]byte) secretbox.Box {
	t.Helper()
	b, err := secretbox.NewAES(active, old...)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// testKind 驗證只看 token 是不是 secret;失敗時 verifyErr 回給呼叫端
type testKind struct {
	verifyErr error
	calls     int
	gotOrg    string
}

func (k *testKind) kind() orgcreds.Kind {
	return orgcreds.Kind{ID: "testkind", Label: "Test", Methods: []string{"pat", "alt"},
		Parse: func(_ string, in orgcreds.CredentialInput) (string, string, error) {
			return orgcreds.ParseTokenInput(in)
		},
		Verify: func(_ context.Context, env orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
			k.calls++
			k.gotOrg = env.Org
			if k.verifyErr != nil {
				return orgcreds.Identity{}, k.verifyErr
			}
			if c.Secret != secret {
				return orgcreds.Identity{}, orgcreds.Rejected("Test", "HTTP 401")
			}
			return orgcreds.Identity{Account: "tester", Scopes: []string{"read"}}, nil
		}}
}

type env struct {
	srv         *httptest.Server
	st          *store.PG
	box         secretbox.Box
	boss, alice *client.Client
}

func newEnv(t *testing.T) *env {
	t.Helper()
	evo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		users := map[string]string{
			"evo-boss":  `{"user":{"id":"e1","email":"Boss@Example.com","name":"老闆","google":true}}`,
			"evo-alice": `{"user":{"id":"e2","email":"alice@example.com","name":"Alice","google":true}}`,
		}
		if u, ok := users[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]; ok {
			_, _ = w.Write([]byte(u))
			return
		}
		_, _ = w.Write([]byte(`{"user":null}`))
	}))
	t.Cleanup(evo.Close)
	st := storetest.New(t)
	b := box(t, key(1))
	svc := &service.Service{Store: st, Evoleap: evo.URL, Bootstrap: "boss@example.com", TTL: 90 * 24 * time.Hour, LoginPerIP: 1000, LoginTotal: 1000, Secrets: b}
	srv := httptest.NewServer(api.New(svc).Handler())
	t.Cleanup(srv.Close)
	e := &env{srv: srv, st: st, box: b}
	e.boss = e.login(t, "evo-boss")
	if _, err := e.boss.CreateOrg("o1", "組織一"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.boss.SaveMember("o1", "alice@example.com", "member"); err != nil {
		t.Fatal(err)
	}
	e.alice = e.login(t, "evo-alice") // 被加進組織之後才登入得了
	return e
}

func (e *env) login(t *testing.T, evo string) *client.Client {
	t.Helper()
	c := client.New(e.srv.URL)
	r, err := c.LoginWithEvoleap(evo, "test")
	if err != nil {
		t.Fatal(err)
	}
	tok := r.Token
	c.Token = func() string { return tok }
	return c
}

func (e *env) raw(t *testing.T, c *client.Client, method, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func noSecret(t *testing.T, what, s string) {
	t.Helper()
	if strings.Contains(s, secret) {
		t.Fatalf("%s 含有機密:%s", what, s)
	}
}

type view struct {
	Kind       string `json:"kind"`
	Method     string `json:"method"`
	Configured bool   `json:"configured"`
	Account    string `json:"account"`
	Hint       string `json:"hint"`
	CheckError string `json:"checkError"`
}

func list(t *testing.T, e *env, c *client.Client) []view {
	t.Helper()
	code, out := e.raw(t, c, "GET", credBase, "")
	if code != 200 {
		t.Fatalf("GET %d %s", code, out)
	}
	var r struct{ Result []view }
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	return r.Result
}

// 登記的種類走完整條 API:設定(驗證後才存)、列表、重新驗證、刪除;回應與稽核都沒有 token
func TestRegisteredKindFullFlow(t *testing.T) {
	tk := &testKind{}
	orgcreds.RegisterKindForTest(t, tk.kind())
	e := newEnv(t)

	if l := list(t, e, e.alice); len(l) != 1 || l[0].Kind != "testkind" || l[0].Configured {
		t.Fatalf("成員讀得到、尚未設定:%+v", l)
	}
	body := `{"method":"alt","token":"` + secret + `"}`
	if code, out := e.raw(t, e.alice, "POST", credBase+"/testkind", body); code != 403 {
		t.Fatalf("成員不能設定:%d %s", code, out)
	}
	code, out := e.raw(t, e.boss, "POST", credBase+"/testkind", body)
	if code != 200 || tk.gotOrg != "o1" {
		t.Fatalf("設定:%d %s org=%q", code, out, tk.gotOrg)
	}
	noSecret(t, "設定的回應", out)
	l := list(t, e, e.alice)
	if !l[0].Configured || l[0].Method != "alt" || l[0].Account != "tester" || l[0].Hint != "cdef" {
		t.Fatalf("%+v", l)
	}
	// 密文存在 store,綁組織與 kind;後端用 StoreSource 才讀得回來
	row, err := e.st.GetOrgSecret("o1", "testkind")
	if err != nil || strings.Contains(row.Sealed, secret) {
		t.Fatalf("%+v %v", row, err)
	}
	c, err := orgcreds.StoreSource{Store: e.st, Box: e.box}.Token(context.Background(), "o1", "testkind")
	if err != nil || c.Secret != secret || c.Method != "alt" {
		t.Fatalf("%v %v", c, err)
	}
	// 驗證不過:400,不存(換成錯的 token 也一樣,舊的憑證不動)
	if code, out := e.raw(t, e.boss, "POST", credBase+"/testkind", `{"token":"wrong-token-value-1234"}`); code != 400 || strings.Contains(out, "wrong-token") {
		t.Fatalf("驗證不過:%d %s", code, out)
	}
	if c, _ := (orgcreds.StoreSource{Store: e.st, Box: e.box}).Token(context.Background(), "o1", "testkind"); c.Secret != secret {
		t.Fatal("驗證不過不能動到舊憑證")
	}
	// 平台連不上:502,訊息是固定句子
	tk.verifyErr = errors.New("dial tcp: https://x/?access_token=" + secret + " boom")
	code, out = e.raw(t, e.boss, "POST", credBase+"/testkind", body)
	if code != 502 {
		t.Fatalf("%d %s", code, out)
	}
	noSecret(t, "502 的回應", out)
	// 重新驗證:失敗不算請求失敗,原因寫進 checkError
	code, out = e.raw(t, e.boss, "POST", credBase+"/testkind/test", "")
	if code != 200 || !strings.Contains(out, "checkError") {
		t.Fatalf("test:%d %s", code, out)
	}
	noSecret(t, "test 的回應", out)
	tk.verifyErr = nil
	if code, out = e.raw(t, e.boss, "POST", credBase+"/testkind/test", ""); code != 200 || strings.Contains(out, "checkError") {
		t.Fatalf("test:%d %s", code, out)
	}
	// 稽核事件名不變,內容沒有 token
	au, _ := e.st.ListAudit(50)
	seen := map[string]bool{}
	for _, a := range au {
		b, _ := json.Marshal(a)
		noSecret(t, "稽核", string(b))
		seen[a.Action] = true
	}
	if !seen["integration.credential.set"] || !seen["integration.credential.test"] {
		t.Fatalf("缺稽核:%v", seen)
	}
	// 刪除
	if code, out := e.raw(t, e.boss, "POST", credBase+"/testkind/delete", ""); code != 200 {
		t.Fatalf("delete:%d %s", code, out)
	}
	if l := list(t, e, e.alice); l[0].Configured {
		t.Fatalf("刪掉了:%+v", l)
	}
	if code, _ := e.raw(t, e.boss, "POST", credBase+"/testkind/delete", ""); code != 404 {
		t.Fatalf("沒設定過 404:%d", code)
	}
	// method 不在登記的清單裡:400
	if code, _ := e.raw(t, e.boss, "POST", credBase+"/testkind", `{"method":"oauth","token":"`+secret+`"}`); code != 400 {
		t.Fatalf("method 不對:%d", code)
	}
}

// 沒登記的種類:設定、刪除、測試一律 400、列表不列;表裡既有的列原封不動(外掛拿掉資料還在),reseal 也照樣處理
func TestUnregisteredKindKeepsRowsAndIsInert(t *testing.T) {
	e := newEnv(t)
	sealed, err := e.box.SealWith([]byte(secret), "org:o1/kind:ghostkind/v1")
	if err != nil {
		t.Fatal(err)
	}
	now := model.Now()
	row := store.OrgSecret{Sealed: sealed, OrgSecretMeta: store.OrgSecretMeta{Org: "o1", Kind: "ghostkind", Method: "pat",
		KeyID: secretbox.SealedKeyID(sealed), Account: "ghost", CheckedAt: &now, UpdatedAt: now}}
	if err := e.st.SaveOrgSecret(row); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/ghostkind", "/ghostkind/delete", "/ghostkind/test"} {
		code, out := e.raw(t, e.boss, "POST", credBase+p, `{"token":"`+secret+`"}`)
		if code != 400 || !strings.Contains(out, "unknown credential kind") {
			t.Errorf("POST %s:%d %s", p, code, out)
		}
		noSecret(t, p, out)
	}
	for _, v := range list(t, e, e.alice) {
		if v.Kind == "ghostkind" {
			t.Fatalf("沒登記的種類不該列出:%+v", v)
		}
	}
	got, err := e.st.GetOrgSecret("o1", "ghostkind")
	if err != nil || got.Sealed != sealed || got.Account != "ghost" {
		t.Fatalf("既有的列要原封不動:%+v %v", got, err)
	}

	// reseal 涵蓋沒登記種類的列
	rot := box(t, key(2), key(1))
	stats, err := orgcreds.ResealSecrets(e.st, rot)
	if err != nil || stats.Total != 1 || stats.Resealed != 1 || len(stats.Failed) != 0 {
		t.Fatalf("%+v %v", stats, err)
	}
	after, _ := e.st.GetOrgSecret("o1", "ghostkind")
	if after.Sealed == sealed || after.KeyID != secretbox.KeyID(key(2)) {
		t.Fatalf("要換成新金鑰:%+v", after)
	}
	if c, err := (orgcreds.StoreSource{Store: e.st, Box: box(t, key(2))}).Token(context.Background(), "o1", "ghostkind"); err != nil || c.Secret != secret {
		t.Fatalf("換完只用新金鑰讀得到:%v %v", c, err)
	}
	// 缺舊金鑰:列為失敗(只有 org/kind)、不中斷;沒金鑰 503
	stats, _ = orgcreds.ResealSecrets(e.st, box(t, key(3)))
	if len(stats.Failed) != 1 || stats.Failed[0] != "o1/ghostkind" {
		t.Fatalf("%+v", stats)
	}
	if _, err := orgcreds.ResealSecrets(e.st, nil); !errors.Is(err, orgcreds.ErrNoKey) {
		t.Fatalf("%v", err)
	}
}

// 沒有 OMIXOR_SECRET_KEY:503,連平台都不打
func TestNoKeyIs503(t *testing.T) {
	tk := &testKind{}
	orgcreds.RegisterKindForTest(t, tk.kind())
	e := newEnv(t)
	st := e.st
	// 另開一個沒設金鑰的 API
	evo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"user":{"id":"e1","email":"Boss@Example.com","name":"老闆","google":true}}`))
	}))
	defer evo.Close()
	srv := httptest.NewServer(api.New(&service.Service{Store: st, Evoleap: evo.URL, Bootstrap: "boss@example.com", TTL: time.Hour, LoginPerIP: 1000, LoginTotal: 1000}).Handler())
	defer srv.Close()
	c := client.New(srv.URL)
	r, err := c.LoginWithEvoleap("evo-boss", "test")
	if err != nil {
		t.Fatal(err)
	}
	tok := r.Token
	c.Token = func() string { return tok }
	e2 := &env{srv: srv, st: st}
	code, out := e2.raw(t, c, "POST", credBase+"/testkind", `{"token":"`+secret+`"}`)
	if code != 503 || tk.calls != 0 {
		t.Fatalf("%d %s calls=%d", code, out, tk.calls)
	}
}

// 登記的規則:格式不對、重複、沒有 method、Parse 或 Verify 是 nil、太晚登記都 panic
func TestRegisterKindPanics(t *testing.T) {
	ok := (&testKind{}).kind()
	with := func(f func(*orgcreds.Kind)) orgcreds.Kind {
		k := ok
		f(&k)
		return k
	}
	panics := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s 應該 panic", name)
			}
		}()
		f()
	}
	register := func(k orgcreds.Kind) func() { return func() { orgcreds.RegisterKindForTest(t, k) } }

	panics("id 格式(大寫)", register(with(func(k *orgcreds.Kind) { k.ID = "Bad" })))
	panics("id 太短", register(with(func(k *orgcreds.Kind) { k.ID = "a" })))
	panics("id 空白", register(with(func(k *orgcreds.Kind) { k.ID = "" })))
	panics("沒有 method", register(with(func(k *orgcreds.Kind) { k.Methods = nil })))
	panics("空白 method", register(with(func(k *orgcreds.Kind) { k.Methods = []string{" "} })))
	panics("Parse nil", register(with(func(k *orgcreds.Kind) { k.Parse = nil })))
	panics("Verify nil", register(with(func(k *orgcreds.Kind) { k.Verify = nil })))

	orgcreds.RegisterKindForTest(t, ok)
	panics("重複", register(ok))

	// 登記表被用過(列表、設定都會用)之後,init 式的 RegisterKind 就太晚了
	_ = orgcreds.Kinds()
	panics("太晚登記", func() { orgcreds.RegisterKind(with(func(k *orgcreds.Kind) { k.ID = "latekind" })) })
	if _, found := orgcreds.KindByID("latekind"); found {
		t.Error("panic 的登記不該留下")
	}
}

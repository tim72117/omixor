package integrations_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"omixor-core/api"
	"omixor-core/api/apitest"
	"omixor-core/client"
	"omixor-core/connectflow"
	"omixor-core/evoleap/evoleaptest"
	"omixor-core/modules/integrations"
	"omixor-core/orgcreds"
	"omixor-core/pkce"
	"omixor-core/service"
	"omixor-core/storetest"
)

// 瀏覽器授權(使用 GitHub / GitLab / Google 登入)端對端:真的 core/api 路由 + 內嵌 PostgreSQL,平台是假的 transport。

const (
	oaPublic  = "https://omixor.example.com"
	oaSecret  = "client-SECRET-0123456789abcdef"
	oaCode    = "the-authorization-CODE"
	oaGitHost = "gitlab.corp.test"
	oaCreds   = "/api/orgs/o1/integrations/credentials"
	oaBase    = "/api/orgs/o1/integrations/"
	googleRO  = "https://www.googleapis.com/auth/cloud-platform.read-only"
)

var oaClientIDs = map[string]string{"github": "Iv23liTESTCLIENT", "gitlab": "gitlab-client-id", "gcp": "123.apps.googleusercontent.com"}

// fakeIdP 三個假平台:權杖會輪替(refresh token 只能用一次)
type fakeIdP struct {
	mu        sync.Mutex
	n         int
	refreshes map[string]string // 有效的 refresh token → 種類
	access    map[string]bool   // 有效的 access token
	challenge string            // 最近一次授權網址的 code_challenge
	scope     string            // 非空:覆蓋回應的 scope
	perm      string            // GitHub 安裝的 contents 權限
	down      bool              // 權杖端點回 503
	apiDown   bool              // GitHub 安裝清單回 503
	refreshed atomic.Int32
	calls     []string // "METHOD host/path"
	auths     []string // "host Authorization"
}

func newIdP() *fakeIdP {
	return &fakeIdP{refreshes: map[string]string{}, access: map[string]bool{}, perm: "read"}
}

func (f *fakeIdP) issue(kind string) map[string]any {
	f.n++
	acc, ref := fmt.Sprintf("%s-ACCESS-%d", kind, f.n), fmt.Sprintf("%s-REFRESH-%d", kind, f.n)
	if kind == "github" {
		acc = "ghu_" + acc
	}
	f.access[acc], f.refreshes[ref] = true, kind
	scope := map[string]string{"github": "", "gitlab": "read_api", "gcp": "openid " + googleRO}[kind]
	if f.scope != "" {
		scope = f.scope
	}
	out := map[string]any{"access_token": acc, "refresh_token": ref, "expires_in": 7200, "scope": scope, "token_type": "bearer"}
	if kind == "gcp" && f.n > 1 { // Google 換新時不給新的 refresh token
		out["expires_in"] = 3600
	}
	return out
}

func (f *fakeIdP) token(kind string, form url.Values) *http.Response {
	if f.down {
		return e2eJSON(503, map[string]any{})
	}
	reject := func(code string) *http.Response {
		if kind == "github" { // GitHub 用 200 + error
			return e2eJSON(200, map[string]any{"error": code, "error_description": "upstream text " + oaSecret})
		}
		return e2eJSON(400, map[string]any{"error": code, "error_description": "upstream text " + oaSecret})
	}
	if form.Get("client_id") != oaClientIDs[kind] || form.Get("client_secret") != oaSecret {
		return reject("invalid_client")
	}
	switch form.Get("grant_type") {
	case "authorization_code":
		if form.Get("code") != oaCode || pkce.Challenge(form.Get("code_verifier")) != f.challenge || !strings.HasPrefix(form.Get("redirect_uri"), oaPublic) {
			return reject("invalid_grant")
		}
	case "refresh_token":
		f.refreshed.Add(1)
		if f.refreshes[form.Get("refresh_token")] != kind {
			return reject("invalid_grant")
		}
		delete(f.refreshes, form.Get("refresh_token"))
	default:
		return reject("unsupported_grant_type")
	}
	return e2eJSON(200, f.issue(kind))
}

func (f *fakeIdP) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	form, _ := url.ParseQuery(string(body))
	f.mu.Lock()
	defer f.mu.Unlock()
	host, path := r.URL.Hostname(), r.URL.Path
	f.calls = append(f.calls, r.Method+" "+host+path)
	f.auths = append(f.auths, host+" "+r.Header.Get("Authorization"))
	bearer := f.access[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	authed := func(v any) (*http.Response, error) {
		if !bearer {
			return e2eJSON(401, map[string]any{}), nil
		}
		return e2eJSON(200, v), nil
	}
	switch host + path {
	case "github.com/login/oauth/access_token":
		return f.token("github", form), nil
	case oaGitHost + "/oauth/token":
		return f.token("gitlab", form), nil
	case "oauth2.googleapis.com/token":
		return f.token("gcp", form), nil
	case oaGitHost + "/oauth/revoke", "oauth2.googleapis.com/revoke":
		delete(f.refreshes, form.Get("token"))
		return e2eJSON(200, map[string]any{}), nil
	case "api.github.com/user":
		return authed(map[string]any{"login": "octo"})
	case "api.github.com/user/installations":
		if f.apiDown {
			return e2eJSON(503, map[string]any{}), nil
		}
		return authed(map[string]any{"installations": []any{map[string]any{"permissions": map[string]any{"metadata": "read", "contents": f.perm}}}})
	case oaGitHost + "/api/v4/user":
		return authed(map[string]any{"username": "gl-boss"})
	case "openidconnect.googleapis.com/v1/userinfo":
		return authed(map[string]any{"email": "boss@corp.test"})
	}
	if host == "api.github.com" && strings.HasPrefix(path, "/applications/") {
		return e2eReply(204, nil, ""), nil
	}
	return authed(map[string]any{}) // 其他讀取 API:有效的權杖就回空物件
}

func (f *fakeIdP) count(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (f *fakeIdP) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

type oaEnv struct {
	*env
	t           *testing.T
	idp         *fakeIdP
	clock       atomic.Int64
	boss, alice *client.Client
	logs        *syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newOAEnv(t *testing.T) *oaEnv {
	t.Helper()
	e := &oaEnv{t: t, idp: newIdP(), logs: &syncBuffer{}}
	prevLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(e.logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLog) })
	integrations.UseTestConfig(t, integrations.Config{}, e.idp, "")
	connectflow.UsePublicURL(t, oaPublic)
	st := storetest.New(t)
	svc := &service.Service{Store: st, Evoleap: evoleaptest.Me(t).URL, Bootstrap: "boss@example.com", TTL: 90 * 24 * time.Hour, LoginPerIP: 1000, LoginTotal: 1000,
		Now: func() time.Time { return time.Now().Add(time.Duration(e.clock.Load())) }, Secrets: mustBox(t, key(1))}
	a := api.New(svc)
	a.Session = apitest.BrowserSession()
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	e.env = &env{t: t, srv: srv, st: st, svc: svc}
	e.boss = e.login("evo-boss")
	if _, err := e.boss.CreateOrg("o1", "組織一"); err != nil {
		t.Fatal(err)
	}
	for who, role := range map[string]string{"boss": "admin", "alice": "member"} {
		if _, err := e.boss.SaveMember("o1", who+"@example.com", role); err != nil {
			t.Fatal(err)
		}
	}
	e.alice = e.login("evo-alice")
	return e
}

// noSecrets 回應、log 都不能有 client secret、授權碼、權杖
func (e *oaEnv) noSecrets(what, s string) {
	e.t.Helper()
	for _, x := range []string{oaSecret, oaCode, "-ACCESS-", "-REFRESH-"} {
		if strings.Contains(s, x) {
			e.t.Fatalf("%s 含有機密 %q:%s", what, x, s)
		}
	}
}

// web 像瀏覽器一樣呼叫;binding 非 nil 時加上綁定 cookie
func (e *oaEnv) web(c *client.Client, method, path, body string, binding *http.Cookie) (int, string, []*http.Cookie) {
	e.t.Helper()
	req := apitest.BrowserRequest(e.t, e.srv.URL, apitest.WebToken(e.t, e.svc, c.Token()), method, path, body)
	if binding != nil {
		req.AddCookie(&http.Cookie{Name: binding.Name, Value: binding.Value})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	e.noSecrets(method+" "+path, string(b))
	return resp.StatusCode, string(b), resp.Cookies()
}

func (e *oaEnv) call(c *client.Client, method, path, body string) (int, string) {
	e.t.Helper()
	code, out := raw(e.t, e.env, c, method, path, body)
	e.noSecrets(method+" "+path, out)
	return code, out
}

func (e *oaEnv) must(code, got int, out, what string) {
	e.t.Helper()
	if code != got {
		e.t.Fatalf("%s:要 %d,實際 %d %s", what, code, got, out)
	}
}

func appBody(kind, extra string) string {
	j := fmt.Sprintf(`{"clientId":%q,"clientSecret":%q%s}`, oaClientIDs[kind], oaSecret, extra)
	b, _ := json.Marshal(j)
	return `{"serviceAccountJson":` + string(b) + `}`
}

// saveApp 網頁登入的管理員存應用程式憑證(GitLab 先設組織網址)
func (e *oaEnv) saveApp(kind string) {
	e.t.Helper()
	extra := ""
	if kind == "gitlab" {
		code, out := e.call(e.boss, "POST", oaBase+"gitlab", `{"baseUrl":"https://`+oaGitHost+`","projects":["g/p"]}`)
		e.must(200, code, out, "GitLab 設定")
		extra = `,"baseUrl":"https://` + oaGitHost + `"`
	}
	code, out, _ := e.web(e.boss, "POST", oaCreds+"/"+kind+"_app", appBody(kind, extra), nil)
	e.must(200, code, out, "存應用程式")
}

func (e *oaEnv) start(kind string) (*url.URL, *http.Cookie) {
	e.t.Helper()
	code, out, cookies := e.web(e.boss, "POST", oaBase+"connect/"+kind, "", nil)
	e.must(200, code, out, "開始")
	var r struct{ Result struct{ URL string } }
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		e.t.Fatal(err)
	}
	u, err := url.Parse(r.Result.URL)
	if err != nil || len(cookies) != 1 {
		e.t.Fatal(out, err, cookies)
	}
	c := cookies[0]
	if c.Name != "__Host-omx_"+kind+"_connect" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		e.t.Fatalf("綁定 cookie:%+v", c)
	}
	q := u.Query()
	if q.Get("client_id") != oaClientIDs[kind] || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" ||
		q.Get("redirect_uri") != oaPublic+"/api/integrations/"+kind+"/oauth/callback" || strings.Contains(r.Result.URL, oaSecret) {
		e.t.Fatalf("授權網址:%s", r.Result.URL)
	}
	e.idp.set(func() { e.idp.challenge = q.Get("code_challenge") })
	return u, c
}

func (e *oaEnv) callback(kind string, q url.Values, binding *http.Cookie) string {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/integrations/"+kind+"/oauth/callback?"+q.Encode(), nil)
	if binding != nil {
		req.AddCookie(&http.Cookie{Name: binding.Name, Value: binding.Value})
	}
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := hc.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	e.noSecrets("回呼導向", loc)
	_, code, ok := strings.Cut(loc, kind+"_connect=")
	if resp.StatusCode != 303 || !ok || !strings.HasPrefix(loc, "/console/#/") {
		e.t.Fatalf("回呼:%d %q", resp.StatusCode, loc)
	}
	return code
}

// finishFlow 走完授權,回傳完成那一步的狀態碼與回應
func (e *oaEnv) finishFlow(kind string) (int, string) {
	e.t.Helper()
	u, bind := e.start(kind)
	if got := e.callback(kind, url.Values{"state": {u.Query().Get("state")}, "code": {oaCode}}, bind); got != "ok" {
		e.t.Fatalf("回呼:%s", got)
	}
	code, out, _ := e.web(e.boss, "POST", oaBase+"connect/"+kind+"/finish", "", bind)
	return code, out
}

func (e *oaEnv) connect(kind string) {
	e.t.Helper()
	e.saveApp(kind)
	code, out := e.finishFlow(kind)
	e.must(200, code, out, "完成")
}

func (e *oaEnv) state(kind string) orgcreds.CredentialView {
	e.t.Helper()
	code, out := e.call(e.alice, "GET", oaCreds, "")
	e.must(200, code, out, "憑證狀態")
	var r struct{ Result []orgcreds.CredentialView }
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		e.t.Fatal(err)
	}
	i := slices.IndexFunc(r.Result, func(v orgcreds.CredentialView) bool { return v.Kind == kind })
	if i < 0 {
		e.t.Fatal(out)
	}
	return r.Result[i]
}

// read 成員用唯讀 API 讀(會用到存著的憑證)
func (e *oaEnv) read(kind string) (int, string) {
	e.t.Helper()
	path := map[string]string{"github": "github/pull?repo=acme/web&number=1", "gitlab": "gitlab/pipelines/1/jobs?project=g/p", "gcp": "gcp/revisions?service=api"}[kind]
	return e.call(e.alice, "GET", oaBase+path, "")
}

func (e *oaEnv) setupRead(kind string) {
	e.t.Helper()
	switch kind {
	case "github":
		code, out := e.call(e.boss, "POST", oaBase+"github", `{"add":["acme/web"]}`)
		e.must(200, code, out, "repo")
	case "gcp":
		code, out := e.call(e.boss, "POST", oaBase+"gcp/settings", `{"project":"proj-one","region":"asia-east1","services":["api"]}`)
		e.must(200, code, out, "GCP 設定")
		if !strings.Contains(out, `"auth":"oauth"`) {
			e.t.Fatal(out)
		}
	}
}

// 每個平台:授權、帳號、讀取用 access token、過期後換新(同時很多請求只換一次)、重新驗證、中斷連線時撤銷
func TestBrowserAuthorization(t *testing.T) {
	for kind, want := range map[string]struct{ account, revoke string }{
		"github": {"octo", "DELETE api.github.com/applications/" + oaClientIDs["github"] + "/grant"},
		"gitlab": {"gl-boss", "POST " + oaGitHost + "/oauth/revoke"},
		"gcp":    {"boss@corp.test", "POST oauth2.googleapis.com/revoke"},
	} {
		t.Run(kind, func(t *testing.T) {
			e := newOAEnv(t)
			e.connect(kind)
			v := e.state(kind)
			if v.Method != "oauth" || v.Account != want.account || v.NeedsReauth || v.Hint != "" {
				t.Fatalf("%+v", v)
			}
			e.setupRead(kind)
			code, out := e.read(kind)
			if code == 409 || code == 403 {
				t.Fatalf("讀取:%d %s", code, out)
			}
			if !slices.ContainsFunc(e.idp.auths, func(a string) bool { return strings.Contains(a, "-ACCESS-1") }) {
				t.Fatalf("讀取沒有用到 access token:%v", e.idp.calls)
			}

			e.clock.Add(int64(3 * time.Hour)) // access token 過期
			var wg sync.WaitGroup
			for range 8 {
				wg.Add(1)
				go func() { defer wg.Done(); e.read(kind) }()
			}
			wg.Wait()
			if n := e.idp.refreshed.Load(); n != 1 {
				t.Fatalf("換新要剛好一次:%d", n)
			}
			if v := e.state(kind); v.NeedsReauth || v.CheckError != "" {
				t.Fatalf("%+v", v)
			}
			// 重新驗證:強制換新(用上一次換到的 refresh token,證明有存下來)
			code, out, _ = e.web(e.boss, "POST", oaCreds+"/"+kind+"/test", "", nil)
			e.must(200, code, out, "重新驗證")
			if strings.Contains(out, "checkError") || e.idp.refreshed.Load() != 2 {
				t.Fatalf("%s %d", out, e.idp.refreshed.Load())
			}

			code, out = e.call(e.boss, "POST", oaCreds+"/"+kind+"/delete", "")
			e.must(200, code, out, "中斷連線")
			if e.idp.count(want.revoke) == 0 {
				t.Fatalf("沒有撤銷:%v", e.idp.calls)
			}
			if v := e.state(kind); v.Configured {
				t.Fatalf("%+v", v)
			}
			audit, err := e.st.ListAudit(100)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(audit)
			e.noSecrets("稽核", string(b))
			e.noSecrets("log", e.logs.String())
		})
	}
}

// 只有網頁登入的組織管理員能設定應用程式、開始與完成授權;omx_ token(管理員也一樣)、成員、未登入都不行
func TestBrowserAuthorizationPermissions(t *testing.T) {
	e := newOAEnv(t)
	for _, kind := range []string{"github", "gitlab", "gcp"} {
		app := oaCreds + "/" + kind + "_app"
		for _, c := range []struct {
			what string
			who  *client.Client
		}{{"管理員 token", e.boss}, {"成員 token", e.alice}} {
			for _, p := range []string{app, app + "/delete", app + "/test", oaBase + "connect/" + kind, oaBase + "connect/" + kind + "/finish"} {
				body := ""
				if p == app {
					body = appBody(kind, "")
				}
				code, out := e.call(c.who, "POST", p, body)
				e.must(403, code, out, c.what+" "+p)
			}
			code, out := e.call(c.who, "GET", oaBase+"connect/"+kind, "")
			e.must(403, code, out, c.what+" 狀態")
		}
		code, out, _ := e.web(e.alice, "POST", oaBase+"connect/"+kind, "", nil)
		e.must(403, code, out, "成員網頁")
		code, out, _ = e.web(e.alice, "POST", app, appBody(kind, ""), nil)
		e.must(403, code, out, "成員網頁存應用程式")
		if code, _ := raw(t, e.env, nil, "POST", oaBase+"connect/"+kind, ""); code != 401 {
			t.Fatalf("未登入:%d", code)
		}
		code, out, _ = e.web(e.boss, "POST", oaBase+"connect/"+kind, "", nil)
		e.must(409, code, out, "還沒有應用程式")
	}
	code, out, _ := e.web(e.boss, "POST", oaBase+"connect/jira", "", nil)
	e.must(404, code, out, "沒有這種")
	// OAuth App 的 client id 不收;通用的設定路由收不進 oauth 憑證
	code, out, _ = e.web(e.boss, "POST", oaCreds+"/github_app", `{"serviceAccountJson":"{\"clientId\":\"Ov23liABC\",\"clientSecret\":\"0123456789abcdef\"}"}`, nil)
	e.must(400, code, out, "OAuth App")
	// 網頁靠 data 的 code、reason 顯示中文說明
	if s := fmt.Sprint(out); !strings.Contains(s, "oauthAppInvalid") || !strings.Contains(s, "githubApp") {
		t.Fatalf("要帶 code 與 reason:%s", s)
	}
	code, out, _ = e.web(e.boss, "POST", oaCreds+"/github", `{"method":"oauth","token":"{\"clientId\":\"x\"}"}`, nil)
	e.must(400, code, out, "手動塞 oauth")
}

// state 與 cookie 綁定、一次性、拒絕
func TestBrowserAuthorizationBinding(t *testing.T) {
	e := newOAEnv(t)
	e.saveApp("github")
	u, bind := e.start("github")
	ok := url.Values{"state": {u.Query().Get("state")}, "code": {oaCode}}
	other := &http.Cookie{Name: bind.Name, Value: "someone-else"}
	for what, got := range map[string]string{
		"沒有 cookie": e.callback("github", ok, nil),
		"別的瀏覽器":     e.callback("github", ok, other),
		"state 不對":  e.callback("github", url.Values{"state": {"x"}, "code": {oaCode}}, bind),
		"別的平台的回呼":   e.callback("gitlab", ok, bind),
	} {
		if got != "expired" {
			t.Fatalf("%s:%s", what, got)
		}
	}
	if got := e.callback("github", url.Values{"state": ok["state"], "error": {"access_denied"}}, bind); got != "denied" {
		t.Fatal(got)
	}
	if got := e.callback("github", ok, bind); got != "expired" {
		t.Fatal("拒絕之後作廢", got)
	}
	code, out := e.finishFlow("github")
	e.must(200, code, out, "完成")
}

// 授權失效:標成要重新授權、不再打平台;連不上不算失效;重新授權之後恢復
func TestBrowserAuthorizationReauth(t *testing.T) {
	for _, kind := range []string{"github", "gitlab", "gcp"} {
		t.Run(kind, func(t *testing.T) {
			e := newOAEnv(t)
			e.connect(kind)
			e.setupRead(kind)
			e.clock.Add(int64(3 * time.Hour))
			e.idp.set(func() { e.idp.down = true })
			code, out := e.read(kind)
			e.must(502, code, out, "平台暫時有問題")
			if v := e.state(kind); v.NeedsReauth {
				t.Fatalf("暫時的錯誤不能讓授權作廢:%+v", v)
			}
			e.idp.set(func() { e.idp.down = false; clear(e.idp.refreshes) })
			code, out = e.read(kind)
			e.must(409, code, out, "授權失效")
			if !strings.Contains(out, "reauthorization required") {
				t.Fatal(out)
			}
			v := e.state(kind)
			if !v.NeedsReauth || v.Account == "" {
				t.Fatalf("%+v", v)
			}
			before := e.idp.refreshed.Load()
			e.read(kind)
			code, out, _ = e.web(e.boss, "POST", oaCreds+"/"+kind+"/test", "", nil)
			e.must(200, code, out, "重新驗證")
			if !strings.Contains(out, `"needsReauth":true`) || e.idp.refreshed.Load() != before {
				t.Fatalf("%s %d/%d", out, before, e.idp.refreshed.Load())
			}
			if kind == "gcp" { // 要重新授權時設定仍能改
				e.setupRead(kind)
			}
			code, out = e.finishFlow(kind)
			e.must(200, code, out, "重新授權")
			if v := e.state(kind); v.NeedsReauth {
				t.Fatalf("%+v", v)
			}
			e.noSecrets("log", e.logs.String())
		})
	}
}

// 超過唯讀的授權不收,原本貼的權杖不動
func TestBrowserAuthorizationRejectsWriteAccess(t *testing.T) {
	for kind, set := range map[string]func(*fakeIdP){
		"github": func(f *fakeIdP) { f.perm = "write" },
		"gitlab": func(f *fakeIdP) { f.scope = "read_api api" },
		"gcp":    func(f *fakeIdP) { f.scope = googleRO + " https://www.googleapis.com/auth/cloud-platform" },
	} {
		t.Run(kind, func(t *testing.T) {
			e := newOAEnv(t)
			e.saveApp(kind)
			e.idp.set(func() { set(e.idp) })
			code, out := e.finishFlow(kind)
			e.must(409, code, out, "寫入權限")
			if v := e.state(kind); v.Configured {
				t.Fatalf("%+v", v)
			}
			if kind == "github" && (e.idp.count("DELETE api.github.com/applications/"+oaClientIDs["github"]+"/token") != 1 ||
				e.idp.count("DELETE api.github.com/applications/"+oaClientIDs["github"]+"/grant") != 0) {
				t.Fatalf("不收的權杖只撤銷自己:%v", e.idp.calls)
			}
		})
	}
}

// 切換方式:貼 PAT 整份取代瀏覽器授權(舊的撤銷);同一帳號重新授權不撤銷
func TestBrowserAuthorizationSwitchToToken(t *testing.T) {
	e := newOAEnv(t)
	e.connect("gitlab")
	code, out := e.finishFlow("gitlab")
	e.must(200, code, out, "同一帳號再授權")
	revoke := "POST " + oaGitHost + "/oauth/revoke"
	if e.idp.count(revoke) != 0 {
		t.Fatalf("同一帳號不撤銷:%v", e.idp.calls)
	}
	// 假的 GitLab 不認 PRIVATE-TOKEN → 驗證不過,舊的授權不動、不撤銷
	code, out = e.call(e.boss, "POST", oaCreds+"/gitlab", `{"token":"glpat-switch-token-value"}`)
	e.must(400, code, out, "驗證不過")
	if v := e.state("gitlab"); v.Method != "oauth" || e.idp.count(revoke) != 0 {
		t.Fatalf("%+v", v)
	}
	e.connect("github")
	e.idp.set(func() { e.idp.access["ghp_switch_token_value_0123"] = true })
	code, out = e.call(e.boss, "POST", oaCreds+"/github", `{"token":"ghp_switch_token_value_0123"}`)
	e.must(200, code, out, "換成 PAT")
	if v := e.state("github"); v.Method != "pat" || v.Account != "octo" || v.Hint != "0123" {
		t.Fatalf("%+v", v)
	}
	if e.idp.count("DELETE api.github.com/applications/"+oaClientIDs["github"]+"/grant") != 1 {
		t.Fatalf("舊的授權要撤銷:%v", e.idp.calls)
	}
}

// GitLab 網址改到別台:權杖不能送過去,也不能開始授權
func TestBrowserAuthorizationGitLabServerBound(t *testing.T) {
	e := newOAEnv(t)
	e.connect("gitlab")
	code, out := e.call(e.boss, "POST", oaBase+"gitlab", `{"baseUrl":"https://evil.example.net"}`)
	e.must(200, code, out, "改網址")
	for _, when := range []time.Duration{0, 3 * time.Hour} {
		e.clock.Add(int64(when))
		code, out = e.read("gitlab")
		e.must(409, code, out, "讀取")
	}
	code, out, _ = e.web(e.boss, "POST", oaBase+"connect/gitlab", "", nil)
	e.must(409, code, out, "開始授權")
	code, out, _ = e.web(e.boss, "POST", oaCreds+"/gitlab/test", "", nil)
	e.must(200, code, out, "重新驗證")
	if slices.ContainsFunc(e.idp.calls, func(c string) bool { return strings.Contains(c, "evil.example.net") }) {
		t.Fatalf("連到別台:%v", e.idp.calls)
	}
}

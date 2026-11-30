package facebook_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"omixor-core/api/apitest"
	"omixor-core/client"
	"omixor-core/modules/facebook"
)

// 使用 Meta 登入(對假的 Graph):app 憑證、開始 → 回呼 → 完成、state 與 cookie 綁定、一次性、逾時、權限、秘密不外流

const (
	publicURL = "https://omixor.example.com"
	appID     = "999000999000"
	appSec    = "0123456789abcdef0123456789abcdef"
	authCode  = "AQB_the_authorization_code"
	shortTok  = "EAAB_ShortUserTokenSSSS0123456789"
	longTok   = "EAAB_LongUserTokenLLLL01234567890"
	credApp   = "/api/orgs/o1/integrations/credentials/facebook_app"
	connect   = o1 + "connect"
	finish    = o1 + "connect/finish"
	callback  = "/api/integrations/facebook/oauth/callback"
)

// serveLogin /oauth/access_token 與 /me/accounts(拿著 f.mu 呼叫);不是這兩條回 false
func (f *fakeGraph) serveLogin(w http.ResponseWriter, r *http.Request, rq fbReq) bool {
	out := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case strings.HasSuffix(r.URL.Path, "/oauth/access_token"):
		q := rq.Query
		switch {
		case q.Get("client_id") != appID || q.Get("client_secret") != appSec:
			graphError(w, 400, 101, "Error validating application. secret="+q.Get("client_secret"))
		case q.Get("grant_type") == "client_credentials":
			out(map[string]any{"access_token": "app-token"})
		case q.Get("grant_type") == "fb_exchange_token" && q.Get("fb_exchange_token") == shortTok:
			out(map[string]any{"access_token": longTok})
		case q.Get("code") == authCode && q.Get("redirect_uri") == publicURL+callback:
			out(map[string]any{"access_token": shortTok})
		default:
			graphError(w, 400, 100, "Invalid verification code "+q.Get("code"))
		}
	case strings.HasSuffix(r.URL.Path, "/me/accounts"):
		if rq.Auth != "Bearer "+longTok {
			graphError(w, 400, 190, "Invalid OAuth access token.")
			return true
		}
		data := f.accounts
		if data == nil {
			data = []any{
				map[string]any{"id": pageA, "name": "Page A", "access_token": tokA},
				map[string]any{"id": pageB, "name": "Page B", "access_token": tokB},
				map[string]any{"id": "333", "name": "No role"}, // 沒有權杖:略過
			}
		}
		out(map[string]any{"data": data})
	default:
		return false
	}
	return true
}

func noLoginSecrets(t *testing.T, what, s string) {
	t.Helper()
	noSecrets(t, what, s)
	for _, x := range []string{appSec, authCode, shortTok, longTok} {
		if strings.Contains(s, x) {
			t.Fatalf("%s:輸出含有秘密 %q:%s", what, x, s)
		}
	}
}

// web 像瀏覽器一樣呼叫(web session cookie;binding 非 nil 時加上綁定 cookie)
func (e *env) web(c *client.Client, method, path string, binding *http.Cookie) (int, string, []*http.Cookie) {
	e.t.Helper()
	req := apitest.BrowserRequest(e.t, e.srv.URL, apitest.WebToken(e.t, e.svc, c.Token()), method, path, "")
	if binding != nil {
		req.AddCookie(&http.Cookie{Name: binding.Name, Value: binding.Value})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	noLoginSecrets(e.t, method+" "+path, string(b))
	return resp.StatusCode, string(b), resp.Cookies()
}

// metaReturns Meta 導回回呼(沒有登入 cookie);回傳導向的 fb_connect 代碼
func (e *env) metaReturns(query url.Values, binding *http.Cookie) string {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+callback+"?"+query.Encode(), nil)
	if binding != nil {
		req.AddCookie(&http.Cookie{Name: binding.Name, Value: binding.Value})
	}
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := hc.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	loc := resp.Header.Get("Location")
	noLoginSecrets(e.t, "回呼的導向", loc)
	code, ok := strings.CutPrefix(loc, "/console/#/automation?tab=facebook&fb_connect=")
	if resp.StatusCode != 303 || !ok || resp.Header.Get("Cache-Control") != "no-store" {
		e.t.Fatalf("回呼:%d %q", resp.StatusCode, loc)
	}
	return code
}

func appCredBody(id, secret string) string {
	return `{"method":"app_secret","serviceAccountJson":` + mustJSON(mustJSON(map[string]string{"appId": id, "appSecret": secret})) + `}`
}

func loginEnv(t *testing.T) (e *env, boss, alice *client.Client) {
	t.Helper()
	facebook.UsePublicURL(t, publicURL)
	e, boss, alice = newEnv(t)
	code, out := e.as(boss, "POST", credApp, appCredBody(appID, appSec))
	e.want(200, code, out, "存 Meta 應用程式")
	noLoginSecrets(t, "存 Meta 應用程式", out)
	return e, boss, alice
}

// start 開始一次登入,回傳授權頁的 state 與綁定 cookie
func (e *env) start(boss *client.Client) (string, *http.Cookie) {
	e.t.Helper()
	code, out, cookies := e.web(boss, "POST", connect, nil)
	e.want(200, code, out, "開始 Meta 登入")
	u, err := url.Parse(result(e.t, out)["url"].(string))
	if err != nil || u.Scheme != "https" || u.Host != "www.facebook.com" || u.Path != "/v24.0/dialog/oauth" {
		e.t.Fatalf("授權頁:%v %v", u, err)
	}
	q := u.Query()
	if q.Get("client_id") != appID || q.Get("redirect_uri") != publicURL+callback || q.Get("response_type") != "code" || q.Get("state") == "" ||
		q.Get("scope") != "pages_show_list,pages_read_engagement,pages_manage_posts,read_insights" {
		e.t.Fatalf("授權參數:%v", q)
	}
	if len(cookies) != 1 {
		e.t.Fatalf("要設一個綁定 cookie:%v", cookies)
	}
	c := cookies[0]
	if c.Name != "__Host-omx_fb_connect" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge <= 0 || c.Value == q.Get("state") {
		e.t.Fatalf("綁定 cookie:%+v", c)
	}
	return q.Get("state"), c
}

func TestMetaLogin(t *testing.T) {
	e, boss, _ := loginEnv(t)
	state, bind := e.start(boss)

	code, out, _ := e.web(boss, "GET", connect, bind)
	e.want(200, code, out, "狀態")
	if st := result(t, out); st["available"] != true || st["pending"] != false || st["redirectUri"] != publicURL+callback {
		t.Fatalf("回呼之前:%s", out)
	}
	code, out, _ = e.web(boss, "POST", finish, bind)
	e.want(409, code, out, "回呼之前不能完成")

	ret := url.Values{"state": {state}, "code": {authCode}}
	if got := e.metaReturns(ret, bind); got != "ok" {
		t.Fatalf("回呼:%s", got)
	}
	if got := e.metaReturns(ret, bind); got != "expired" {
		t.Fatalf("回呼只收一次:%s", got)
	}
	code, out, _ = e.web(boss, "GET", connect, bind)
	e.want(200, code, out, "狀態")
	if result(t, out)["pending"] != true {
		t.Fatalf("回呼之後要等著完成:%s", out)
	}

	code, out, cookies := e.web(boss, "POST", finish, bind)
	e.want(200, code, out, "完成")
	if n := len(list(t, result(t, out)["pages"])); n != 2 {
		t.Fatalf("專頁:%s", out)
	}
	if len(cookies) != 1 || cookies[0].MaxAge >= 0 {
		t.Fatalf("完成後要清綁定 cookie:%v", cookies)
	}
	// 存進和貼權杖相同的憑證,讀取照常
	code, out = e.as(boss, "GET", "/api/orgs/o1/integrations/credentials", "")
	e.want(200, code, out, "憑證狀態")
	noLoginSecrets(t, "憑證狀態", out)
	if !strings.Contains(out, `"2 pages"`) || !strings.Contains(out, `"app `+appID+`"`) {
		t.Fatalf("憑證狀態:%s", out)
	}
	code, out = e.as(boss, "GET", o1+"pages", "")
	e.want(200, code, out, "讀專頁")

	code, out, _ = e.web(boss, "POST", finish, bind)
	e.want(409, code, out, "完成只能一次")
}

func TestMetaLoginBinding(t *testing.T) {
	e, boss, _ := loginEnv(t)
	state, bind := e.start(boss)
	other := &http.Cookie{Name: bind.Name, Value: "someone-else"}
	ok := url.Values{"state": {state}, "code": {authCode}}
	for what, got := range map[string]string{
		"沒有 cookie":   e.metaReturns(ok, nil),
		"別的瀏覽器":       e.metaReturns(ok, other),
		"state 不對":    e.metaReturns(url.Values{"state": {"x"}, "code": {authCode}}, bind),
		"沒有 state":    e.metaReturns(url.Values{"code": {authCode}}, bind),
		"沒有授權碼":       e.metaReturns(url.Values{"state": {state}}, bind),
		"拒絕但 state 錯": e.metaReturns(url.Values{"state": {"x"}, "error": {"access_denied"}}, bind),
	} {
		if got != "expired" {
			t.Fatalf("%s:%s", what, got)
		}
	}
	// 上面都不能弄壞進行中的登入
	if got := e.metaReturns(ok, bind); got != "ok" {
		t.Fatalf("進行中的登入被弄壞:%s", got)
	}
	code, out, _ := e.web(boss, "POST", finish, other)
	e.want(409, code, out, "別的瀏覽器不能完成")
	code, out, _ = e.web(boss, "POST", finish, bind)
	e.want(200, code, out, "原本的瀏覽器")

	// 拒絕:交易作廢
	state, bind = e.start(boss)
	if got := e.metaReturns(url.Values{"state": {state}, "error": {"access_denied"}}, bind); got != "denied" {
		t.Fatalf("拒絕:%s", got)
	}
	if got := e.metaReturns(url.Values{"state": {state}, "code": {authCode}}, bind); got != "expired" {
		t.Fatalf("拒絕之後:%s", got)
	}

	// 逾時
	state, bind = e.start(boss)
	e.advance(11 * time.Minute)
	if got := e.metaReturns(url.Values{"state": {state}, "code": {authCode}}, bind); got != "expired" {
		t.Fatalf("逾時:%s", got)
	}
}

func TestMetaLoginPermissions(t *testing.T) {
	e, boss, alice := loginEnv(t)
	for _, p := range []string{connect, finish} {
		code, out, _ := e.web(alice, "POST", p, nil)
		e.want(403, code, out, "成員 "+p)
		code, out = e.as(boss, "POST", p, "") // 管理員的 omx_ token 也不行
		e.want(403, code, out, "token "+p)
	}
	code, out := e.as(boss, "GET", connect, "")
	e.want(403, code, out, "token 讀狀態")
}

func TestMetaLoginSetup(t *testing.T) {
	facebook.UsePublicURL(t, "")
	e, boss, _ := newEnv(t)
	code, out, _ := e.web(boss, "POST", connect, nil)
	e.want(409, code, out, "沒有對外網址")
	facebook.UsePublicURL(t, publicURL)
	code, out, _ = e.web(boss, "POST", connect, nil)
	e.want(409, code, out, "沒有 Meta 應用程式")

	code, out = e.as(boss, "POST", credApp, appCredBody(appID, strings.Repeat("f", 32)))
	e.want(400, code, out, "secret 不對就不存")
	if strings.Contains(out, strings.Repeat("f", 32)) {
		t.Fatalf("錯誤回顯了 secret:%s", out)
	}
	code, out = e.as(boss, "POST", credApp, appCredBody("not-a-number", appSec))
	e.want(400, code, out, "appId 要是數字")
	noLoginSecrets(t, "appId 錯誤", out)
}

// 完成時 Meta 拒絕或沒有可管理的專頁:固定訊息,原本貼的權杖不動
func TestMetaLoginFailureKeepsPastedTokens(t *testing.T) {
	e, boss, _ := loginEnv(t)
	e.setup(boss)

	state, bind := e.start(boss)
	e.metaReturns(url.Values{"state": {state}, "code": {"wrong-code"}}, bind)
	code, out, _ := e.web(boss, "POST", finish, bind)
	e.want(502, code, out, "授權碼被拒")
	if strings.Contains(out, "wrong-code") {
		t.Fatalf("回顯了授權碼:%s", out)
	}

	e.fg.mu.Lock()
	e.fg.accounts = []any{}
	e.fg.mu.Unlock()
	state, bind = e.start(boss)
	e.metaReturns(url.Values{"state": {state}, "code": {authCode}}, bind)
	code, out, _ = e.web(boss, "POST", finish, bind)
	e.want(409, code, out, "沒有專頁")

	code, out = e.as(boss, "GET", o1+"pages", "")
	e.want(200, code, out, "貼的權杖還在")
}

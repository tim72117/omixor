package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"omixor-core/config"
	"omixor-core/ldapauth"
	"omixor-core/ldapauth/ldaptest"
	"omixor-core/model"
	"omixor-core/service"
)

// 瀏覽器的 LDAP 登入、目錄重新確認、停用撤銷、認證狀態與受限專案開關(目錄是假的,不連真的服務)

// webDir 假目錄,加上重新確認、唯讀資訊與連線測試
type webDir struct {
	*ldaptest.Directory
	recheck, check error
}

func (d *webDir) CanRecheck() bool { return true }
func (d *webDir) Recheck(account string) (*ldapauth.Identity, error) {
	if d.recheck != nil {
		return nil, d.recheck
	}
	return &ldapauth.Identity{ID: account}, nil
}
func (d *webDir) Describe() ldapauth.Description {
	return ldapauth.Description{Server: "ldaps://dir.example.test:636", Encryption: ldapauth.EncryptionLDAPS, VerifyCert: true, ServiceAccount: true}
}
func (d *webDir) Check() error { return d.check }

func newWebLDAP(t *testing.T) (*oaHTTP, *fakeEvoleap, *webDir) {
	t.Helper()
	o, f := newWebUI(t)
	d := &webDir{Directory: &ldaptest.Directory{Users: map[string]ldaptest.Entry{
		"carol": {PW: "pw-carol", Name: "Carol", Mail: "carol@x"},
		"root":  {PW: "pw-root", Name: "Root", Mail: "root@x"},
	}}}
	o.svc.LDAP, o.svc.LDAPAdmins = d, []string{"root"}
	// status 的 methods 在請求時讀,不用重建 handler;這裡重建只是讓限頻與其他狀態乾淨
	o.h = HandlerWith(o.svc, config.LoadFrom(envMap(map[string]string{"OMIXOR_PUBLIC_URL": "https://" + tWebHost, "OMIXOR_UI_DIR": testUIDir(t)}), config.Server))
	return o, f, d
}

// ldapPost 像登入頁一樣送帳密(帶 CSRF 標頭與同源 Origin)
func ldapPost(o *oaHTTP, user, pw string, hdr ...string) *httptest.ResponseRecorder {
	if hdr == nil {
		hdr = []string{"X-Omixor-CSRF", "1", "Origin", "http://example.com"}
	}
	return o.do("POST", "/api/auth/web/login", `{"username":"`+user+`","password":"`+pw+`"}`, hdr...)
}

func ldapSession(t *testing.T, o *oaHTTP, user, pw string) string {
	t.Helper()
	w := ldapPost(o, user, pw)
	wantCode(t, w, 200, "LDAP 登入 "+user)
	c := respCookie(w, tSessionCookie)
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Fatalf("session cookie:%+v", c)
	}
	noCredentials(t, w, "登入回應")
	return c.Value
}

func TestWebLDAPLogin(t *testing.T) {
	o, _, _ := newWebLDAP(t)
	if m := jsonBody(t, o.do("GET", "/api/auth/web/status", ""))["methods"].([]any); len(m) != 2 || m[1] != "ldap" {
		t.Fatalf("methods:%v", m)
	}
	// 缺 CSRF 標頭、別的來源:不登入、沒有 cookie
	for what, hdr := range map[string][]string{
		"缺 CSRF": {"Origin", "http://example.com"},
		"別的來源":   {"X-Omixor-CSRF", "1", "Origin", "https://evil.test"},
	} {
		w := ldapPost(o, "carol", "pw-carol", hdr...)
		wantCode(t, w, 403, what)
		if respCookie(w, tSessionCookie) != nil {
			t.Fatal(what + ":不能給 cookie")
		}
	}
	w := ldapPost(o, "carol", "wrong")
	wantCode(t, w, 401, "密碼錯")
	if respCookie(w, tSessionCookie) != nil {
		t.Fatal("密碼錯不能給 cookie")
	}

	tok := ldapSession(t, o, "carol", "pw-carol")
	// 第一次登入的人不屬於任何組織;和 REST 的 LDAP 登入規則一樣
	wantCode(t, browser(o, tok, "GET", "/api/orgs/o/members", ""), 403, "沒有組織")
	wantCode(t, o.do("GET", "/api/orgs", "", "Authorization", "Bearer "+tok), 403, "web token 當 Bearer")
	wantCode(t, browser(o, tok, "POST", "/api/auth/pair", ""), 403, "不能換長期 token")
	wantCode(t, browser(o, tok, "GET", "/api/admin/auth", ""), 403, "一般使用者看不到認證設定")
	wantCode(t, browser(o, tok, "POST", "/api/auth/web/logout", ""), 200, "登出")
	wantCode(t, browser(o, tok, "GET", "/api/orgs", ""), 401, "登出後")
}

// LDAP 管理員名單上的人在瀏覽器裡和其他伺服器管理員一樣降級
func TestWebLDAPAdminStaysDowngraded(t *testing.T) {
	o, _, _ := newWebLDAP(t)
	tok := ldapSession(t, o, "root", "pw-root")
	wantCode(t, browser(o, tok, "GET", "/api/admin/auth", ""), 200, "管理員專用頁")
	wantCode(t, browser(o, tok, "GET", "/api/orgs/o/members", ""), 403, "不是成員的組織")
	wantCode(t, browser(o, tok, "GET", "/api/admin/tokens", ""), 403, "沒開放的管理路由")
}

func TestWebLDAPDisabledAndLockout(t *testing.T) {
	o, _, d := newWebLDAP(t)
	ldapSession(t, o, "carol", "pw-carol")
	u, err := o.svc.Store.UserByEmail("carol@x")
	if err != nil {
		t.Fatal(err)
	}
	u.Disabled = true
	if err := o.svc.Store.SaveUser(*u); err != nil {
		t.Fatal(err)
	}
	w := ldapPost(o, "carol", "pw-carol")
	wantCode(t, w, 403, "停用的帳號")
	if respCookie(w, tSessionCookie) != nil {
		t.Fatal("停用的帳號不能給 cookie")
	}
	// 帳號失敗鎖定(和 REST 的 LDAP 登入同一份):鎖住之後不再問目錄
	for i := 0; i < 5; i++ {
		wantCode(t, ldapPost(o, "root", "wrong"), 401, "輸錯")
	}
	calls := d.Calls
	w = ldapPost(o, "root", "pw-root")
	wantCode(t, w, 429, "鎖定")
	if w.Header().Get("Retry-After") == "" || d.Calls != calls {
		t.Fatalf("Retry-After %q、目錄被問了 %d 次", w.Header().Get("Retry-After"), d.Calls-calls)
	}
}

func TestWebLDAPNotEnabled(t *testing.T) {
	o, _ := newWebUI(t)
	w := ldapPost(o, "carol", "pw-carol")
	wantCode(t, w, 404, "沒啟用 LDAP")
	if respCookie(w, tSessionCookie) != nil {
		t.Fatal("不能給 cookie")
	}
}

func TestWebLDAPRecheck(t *testing.T) {
	o, f, d := newWebLDAP(t)
	tok := ldapSession(t, o, "carol", "pw-carol")
	evo := webSessionFor(t, o, f, "ev-2", "amy@x")

	d.recheck = ldapauth.ErrAccountDisabled
	wantCode(t, browser(o, tok, "GET", "/api/orgs", ""), 200, "剛登入過,還不用確認")
	*o.now = o.now.Add(11 * time.Minute)
	d.recheck = errors.New("connection refused")
	wantCode(t, browser(o, tok, "GET", "/api/orgs", ""), 503, "目錄故障:暫時不給用")
	w := browser(o, tok, "GET", "/api/auth/web/status", "")
	if respCookie(w, tSessionCookie) != nil || jsonBody(t, w)["unavailable"] == nil {
		t.Fatalf("目錄故障不能清 cookie:%s", w.Body.String())
	}
	d.recheck = nil
	wantCode(t, browser(o, tok, "GET", "/api/orgs", ""), 200, "目錄恢復")
	*o.now = o.now.Add(11 * time.Minute)
	d.recheck = ldapauth.ErrAccountDisabled
	wantCode(t, browser(o, tok, "GET", "/api/orgs", ""), 401, "目錄停用")
	d.recheck = nil
	wantCode(t, browser(o, tok, "GET", "/api/orgs", ""), 401, "撤銷後不會復活")
	wantCode(t, browser(o, evo, "GET", "/api/orgs", ""), 200, "evoleap 的 session 不受影響")
}

// 目錄故障時仍然能登出
func TestWebLDAPLogoutWhileDirectoryDown(t *testing.T) {
	o, _, d := newWebLDAP(t)
	tok := ldapSession(t, o, "carol", "pw-carol")
	*o.now = o.now.Add(11 * time.Minute)
	d.recheck = errors.New("connection refused")
	wantCode(t, browser(o, tok, "POST", "/api/auth/web/logout", ""), 200, "登出")
	d.recheck = nil
	wantCode(t, browser(o, tok, "GET", "/api/orgs", ""), 401, "登出後")
}

// 停用撤銷 CLI token、web session、配對碼;重新啟用不復活。別人的不受影響
func TestDisableRevokesLogins(t *testing.T) {
	o, f := newWebUI(t)
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	if err := o.svc.Store.CreateToken(model.Token{ID: "t_amy", UserID: "u2", Device: "cli", CreatedAt: model.Now(), Hash: service.HashToken("omx_amy")}); err != nil {
		t.Fatal(err)
	}
	p, err := o.svc.Authenticate("omx_amy")
	if err != nil {
		t.Fatal(err)
	}
	pair, err := o.svc.CreatePairCode(p)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := o.svc.Authenticate("omx_mac")
	if err != nil {
		t.Fatal(err)
	}
	admin.User.Role = "admin"
	for _, disabled := range []bool{true, false} {
		if err := o.svc.SetUserDisabled(admin, "amy@x", disabled); err != nil {
			t.Fatal(err)
		}
	}
	wantCode(t, o.do("GET", "/api/orgs", "", "Authorization", "Bearer omx_amy"), 401, "CLI token")
	wantCode(t, browser(o, amy, "GET", "/api/orgs", ""), 401, "web session")
	if _, err := o.svc.ClaimPairCode(pair.Code, "手機", "1.1.1.1"); service.Code(err) != 401 {
		t.Fatalf("配對碼:%v", err)
	}
	wantCode(t, o.do("GET", "/api/orgs", "", "Authorization", "Bearer omx_mac"), 200, "別人的 token")
}

// 停用期間沒撤銷到的登入(舊版停用的帳號),啟用時撤銷
func TestEnableRevokesLeftoverLogins(t *testing.T) {
	o, _ := newWebUI(t)
	if err := o.svc.Store.CreateToken(model.Token{ID: "t_amy", UserID: "u2", Device: "cli", CreatedAt: model.Now(), Hash: service.HashToken("omx_amy")}); err != nil {
		t.Fatal(err)
	}
	u, err := o.svc.Store.UserByID("u2")
	if err != nil {
		t.Fatal(err)
	}
	u.Disabled = true
	if err := o.svc.Store.SaveUser(*u); err != nil {
		t.Fatal(err)
	}
	admin, err := o.svc.Authenticate("omx_mac")
	if err != nil {
		t.Fatal(err)
	}
	admin.User.Role = "admin"
	if err := o.svc.SetUserDisabled(admin, "amy@x", false); err != nil {
		t.Fatal(err)
	}
	wantCode(t, o.do("GET", "/api/orgs", "", "Authorization", "Bearer omx_amy"), 401, "舊 token")
}

func TestWebAuthStatus(t *testing.T) {
	o, f, d := newWebLDAP(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")

	w := browser(o, boss, "GET", "/api/admin/auth", "")
	wantCode(t, w, 200, "狀態")
	noCredentials(t, w, "認證狀態")
	st := jsonBody(t, w)["result"].(map[string]any)
	ldap := st["ldap"].(map[string]any)
	if st["evoleap"] == nil || st["gitlab"] != nil || ldap["server"] != "ldaps://dir.example.test:636" || ldap["recheck"] != true {
		t.Fatalf("內容:%s", w.Body.String())
	}
	for _, bad := range []string{"password", "bindDN", "pw-root"} {
		if strings.Contains(w.Body.String(), bad) {
			t.Fatalf("不能帶 %s:%s", bad, w.Body.String())
		}
	}

	w = browser(o, boss, "POST", "/api/admin/auth/test", `{"url":"ldap://evil.test"}`) // 輸入一律不看
	wantCode(t, w, 200, "測試")
	if r := jsonBody(t, w)["result"].(map[string]any); r["ok"] != true {
		t.Fatalf("測試:%v", r)
	}
	// 失敗只給固定句子,原文不外流
	d.check = &ldapauth.StageError{Stage: ldapauth.StageDial, Cause: errors.New("dial tcp 10.0.0.9:636: refused")}
	w = browser(o, boss, "POST", "/api/admin/auth/test", `{}`)
	wantCode(t, w, 200, "測試失敗")
	if r := jsonBody(t, w)["result"].(map[string]any); r["ok"] != false || strings.Contains(w.Body.String(), "10.0.0.9") {
		t.Fatalf("測試失敗:%s", w.Body.String())
	}
}

// 受限旗標:只有組織管理員能改(專案管理員也不行)
func TestWebProjectRestrictedPermission(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x") // o 的組織管理員
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")   // o 的成員
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")   // 別組織
	admin, err := o.svc.Authenticate("omx_mac")
	if err != nil {
		t.Fatal(err)
	}
	prj, err := o.svc.CreateProject(admin, "o", service.ProjectInput{Name: "p", Key: "WEB"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/orgs/o/projects/" + prj.ID
	restricted := func() bool {
		x, err := o.svc.Store.GetProject("o", prj.ID)
		if err != nil {
			t.Fatal(err)
		}
		return x.Restricted
	}
	wantCode(t, browser(o, amy, "PUT", path, `{"restricted":true}`), 403, "成員")
	wantCode(t, browser(o, zed, "PUT", path, `{"restricted":true}`), 403, "別組織")
	wantCode(t, o.do("PUT", path, `{"restricted":true}`, "Cookie", tSessionCookie+"="+boss), 403, "缺 CSRF")
	if restricted() {
		t.Fatal("被拒絕的請求不能改")
	}
	wantCode(t, browser(o, boss, "PUT", path, `{"restricted":true}`), 200, "組織管理員")
	if !restricted() {
		t.Fatal("要改成受限")
	}
	wantCode(t, browser(o, boss, "POST", path+"/members", `{"actor":"amy@x","role":"admin"}`), 200, "升專案管理員")
	wantCode(t, browser(o, amy, "PUT", path, `{"restricted":false}`), 403, "專案管理員不能改成公開")
	if !restricted() {
		t.Fatal("要維持受限")
	}
}

// 用 token 登入時自己把裝置名稱填成 web:,放進 cookie 也不是瀏覽器 session
func TestTokenNamedWebIsNotCookieSession(t *testing.T) {
	o, _, _ := newWebLDAP(t)
	real := ldapSession(t, o, "root", "pw-root")
	wantCode(t, browser(o, real, "GET", "/api/admin/audit", ""), 200, "真的 web session")
	for _, device := range []string{"web:x", "web:ldap:root"} {
		res, err := o.svc.LoginWithLDAP("root", "pw-root", device, "1.1.1.1")
		if err != nil {
			t.Fatal(err)
		}
		wantCode(t, browser(o, res.Token, "GET", "/api/admin/audit", ""), 401, "cookie:"+device)
		req := httptest.NewRequest("GET", "/api/auth/me", nil)
		req.Header.Set("Authorization", "Bearer "+res.Token)
		w := httptest.NewRecorder()
		o.h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("Bearer 要能用(%s):%d %s", device, w.Code, w.Body)
		}
	}
}

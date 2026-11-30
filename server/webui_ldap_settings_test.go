package server

import (
	"encoding/json"
	"strings"
	"testing"

	"omixor-core/config"
	"omixor-core/ldapauth"
	"omixor-core/ldapauth/ldaptest"
	"omixor-core/secretbox"
	"omixor-core/service"
)

// 網頁設定 LDAP 的 HTTP 行為(目錄是假的;規則本身在 core/service 的測試)

const (
	tBindPW    = "svc-SECRETPASSWORD"
	ldapPath   = "/api/admin/auth/ldap"
	ldapSaveIn = `{"config":{"enabled":true,"url":"ldaps://dir.example.test:636","bindDN":"cn=svc,dc=x","baseDN":"dc=x","admins":["root"]},` +
		`"bindPassword":"` + tBindPW + `","testUsername":"root","testPassword":"pw-root"}`
)

func fakeDirectoryFactory(ldapauth.Config) (service.Directory, error) {
	return &ldaptest.Directory{Users: map[string]ldaptest.Entry{"root": {PW: "pw-root", Name: "Root", Mail: "root@x"}}}, nil
}

func newWebLDAPSettings(t *testing.T) (*oaHTTP, string, string) {
	t.Helper()
	o, f := newWebUI(t)
	box, err := secretbox.NewAES([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	o.svc.Secrets, o.svc.NewLDAPDirectory = box, fakeDirectoryFactory
	if err := configureLDAP(o.svc, ldapEnvMap(nil)); err != nil {
		t.Fatal(err)
	}
	return o, webSessionFor(t, o, f, "ev-1", "boss@x"), webSessionFor(t, o, f, "ev-2", "amy@x")
}

func TestWebLDAPSettingsSaveWithoutRestart(t *testing.T) {
	o, boss, amy := newWebLDAPSettings(t)
	methods := func() int { return len(jsonBody(t, o.do("GET", "/api/auth/web/status", ""))["methods"].([]any)) }
	if methods() != 1 {
		t.Fatal("一開始沒有 LDAP")
	}
	wantCode(t, ldapPost(o, "root", "pw-root"), 404, "還沒設定")

	// 只有瀏覽器登入的伺服器管理員;omx_ token(就算是伺服器管理員)不行
	wantCode(t, browser(o, amy, "GET", ldapPath, ""), 403, "成員")
	for _, c := range [][2]string{{"GET", ldapPath}, {"POST", ldapPath}, {"POST", ldapPath + "/test"}} {
		wantCode(t, o.do(c[0], c[1], ldapSaveIn, "Authorization", "Bearer omx_mac"), 403, "管理員的 omx_ token "+c[1])
	}
	wantCode(t, o.do("POST", ldapPath, ldapSaveIn, "Cookie", tSessionCookie+"="+boss), 403, "缺 CSRF")

	w := browser(o, boss, "POST", ldapPath+"/test", ldapSaveIn)
	wantCode(t, w, 200, "測試")
	if r := jsonBody(t, w)["result"].(map[string]any); r["ok"] != true || r["admin"] != true {
		t.Fatalf("測試:%v", r)
	}
	for _, w := range []struct{ method, body string }{{"POST", ldapSaveIn}, {"GET", ""}} {
		res := browser(o, boss, w.method, ldapPath, w.body)
		wantCode(t, res, 200, w.method)
		if s := res.Body.String(); strings.Contains(s, tBindPW) || strings.Contains(s, "pw-root") || res.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s:%s", w.method, s)
		}
	}
	if methods() != 2 {
		t.Fatal("存完立刻有 LDAP 登入")
	}
	// LDAP 帳號儲存要重新輸入自己的密碼;失敗不能是 401(畫面會當成 session 失效),密碼不進回應
	root := ldapSession(t, o, "root", "pw-root")
	withPW := func(pw string) string {
		return strings.Replace(ldapSaveIn, `{"config"`, `{"currentPassword":"`+pw+`","config"`, 1)
	}
	for what, body := range map[string]string{"沒給密碼": ldapSaveIn, "密碼錯": withPW("nope-SECRET")} {
		res := browser(o, root, "POST", ldapPath, body)
		wantCode(t, res, 400, what)
		if strings.Contains(res.Body.String(), "SECRET") {
			t.Fatalf("%s:%s", what, res.Body.String())
		}
	}
	wantCode(t, browser(o, root, "POST", ldapPath, `{"config":{"enabled":false}}`), 400, "停用也要密碼")
	wantCode(t, browser(o, root, "POST", ldapPath, withPW("pw-root")), 200, "密碼對了")
	audit := browser(o, boss, "GET", "/api/admin/audit?limit=100", "")
	if s := audit.Body.String(); !strings.Contains(s, "auth.ldap.settings.save") || strings.Contains(s, tBindPW) || strings.Contains(s, "pw-root") {
		t.Fatalf("稽核:%s", s)
	}

	// 測試帳密錯不能回 401(畫面會當成 session 失效)
	bad := strings.Replace(ldapSaveIn, `"testPassword":"pw-root"`, `"testPassword":"nope"`, 1)
	wantCode(t, browser(o, boss, "POST", ldapPath, bad), 400, "存:測試密碼錯")
	wantCode(t, browser(o, boss, "POST", ldapPath+"/test", bad), 200, "測:測試密碼錯")
	w = browser(o, boss, "POST", ldapPath, `{"bindPassword": "`+tBindPW)
	wantCode(t, w, 400, "壞掉的 JSON")
	if strings.Contains(w.Body.String(), tBindPW) {
		t.Fatal("錯誤不能帶輸入")
	}
}

func TestWebLDAPSettingsEnvReadOnly(t *testing.T) {
	o, f := newWebUI(t)
	env := map[string]string{"OMIXOR_LDAP_URL": "ldap://ad.example.com:389", "OMIXOR_LDAP_BIND_DN": "cn=svc",
		"OMIXOR_LDAP_BIND_PASSWORD": tBindPW, "OMIXOR_LDAP_BASE_DN": "dc=x", "OMIXOR_LDAP_ADMINS": "boss"}
	if err := configureLDAP(o.svc, ldapEnvMap(env)); err != nil {
		t.Fatal(err)
	}
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	w := browser(o, boss, "GET", ldapPath, "")
	wantCode(t, w, 200, "讀")
	if strings.Contains(w.Body.String(), tBindPW) {
		t.Fatalf("密碼:%s", w.Body.String())
	}
	var out struct{ Result service.LDAPSettingsView }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	v := out.Result
	if v.Source != "env" || v.Editable || v.Config.URL != "ldap://ad.example.com:389" || len(v.EnvVars) != 5 || len(v.Warnings) != 1 {
		t.Fatalf("%+v", v)
	}
	wantCode(t, browser(o, boss, "POST", ldapPath, ldapSaveIn), 409, "唯讀")
}

// 存的設定壞掉:啟動照常
func TestStartupWithBrokenStoredLDAP(t *testing.T) {
	o, boss, _ := newWebLDAPSettings(t)
	wantCode(t, browser(o, boss, "POST", ldapPath, ldapSaveIn), 200, "存")
	restarted := &service.Service{Store: o.svc.Store} // 沒有金鑰
	cfg := config.LoadFrom(envMap(map[string]string{"OMIXOR_PUBLIC_URL": "https://omixor.example.test"}), config.Server)
	if err := configureLogins(restarted, cfg, t.Logf); err != nil {
		t.Fatal(err)
	}
	if restarted.LDAPSettings().Dir != nil {
		t.Fatal("解不開密碼不能啟用")
	}
}

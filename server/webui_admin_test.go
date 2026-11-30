package server

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// 伺服器管理員專用的瀏覽器路由(serverAdminPatterns)與專案成員、倉庫連結:誰能呼叫、誰一定被擋

const webRouteDenied = "網頁版的登入不能做這個操作"

// adminCalls 每一條 serverAdminPatterns 的實際呼叫(body 是有效的:被擋一定是因為身分)
var adminCalls = [][3]string{
	{"GET", "/api/admin/audit?limit=100", ""},
	{"GET", "/api/admin/users", ""},
	{"POST", "/api/admin/users/disable", `{"email":"zed@x","disabled":true}`},
	{"POST", "/api/admin/users/oauth-revoke", `{"email":"zed@x"}`},
	{"GET", "/api/system/features", ""},
	{"POST", "/api/system/features", `{"features":{"channels":false}}`},
	{"GET", "/api/admin/auth", ""},
	{"POST", "/api/admin/auth/test", `{}`},
	{"GET", "/api/admin/auth/ldap", ""},
	{"POST", "/api/admin/auth/ldap", `{"config":{"enabled":true,"url":"ldaps://dir.example.test","userDNTemplate":"%s@x"},"testUsername":"a","testPassword":"b"}`},
	{"POST", "/api/admin/auth/ldap/test", `{"config":{"url":"ldaps://dir.example.test","userDNTemplate":"%s@x"},"testUsername":"a","testPassword":"b"}`},
}

func userDisabled(t *testing.T, o *oaHTTP, id string) bool {
	t.Helper()
	u, err := o.svc.Store.UserByID(id)
	if err != nil {
		t.Fatal(err)
	}
	return u.Disabled
}

// 伺服器層的狀態沒被動到(被拒絕的請求之後用)
func wantUntouched(t *testing.T, o *oaHTTP) {
	t.Helper()
	if userDisabled(t, o, "u3") {
		t.Fatal("被拒絕的請求不能停用使用者")
	}
	if f, err := o.svc.Store.GetServerFeatures(); err == nil && len(f.Features) != 0 {
		t.Fatalf("被拒絕的請求不能改系統層功能:%v", f.Features)
	}
}

// 開給瀏覽器的 /api/admin 與 /api/system 路由就是這幾條:新增要改這份清單(同時想清楚回應有沒有憑證、能不能提升權限)
func TestWebServerAdminRouteList(t *testing.T) {
	var got []string
	for p := range newWebRouteSet() {
		if strings.Contains(p, "/api/admin") || strings.Contains(p, "/api/system") {
			got = append(got, p)
		}
	}
	slices.Sort(got)
	want := []string{"GET /api/admin/audit", "GET /api/admin/auth", "GET /api/admin/auth/ldap", "GET /api/admin/users", "GET /api/system/features",
		"POST /api/admin/auth/ldap", "POST /api/admin/auth/ldap/test", "POST /api/admin/auth/test", "POST /api/admin/users/disable",
		"POST /api/admin/users/oauth-revoke", "POST /api/system/features"}
	if !slices.Equal(got, want) {
		t.Fatalf("管理路由:%v", got)
	}
	if len(adminCalls) != len(serverAdminPatterns) {
		t.Fatal("每一條 serverAdminPatterns 都要在 adminCalls 裡測")
	}
}

func TestWebServerAdminDenied(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x") // o 的成員
	zed := webSessionFor(t, o, f, "ev-3", "zed@x") // o2 的組織管理員,不是伺服器管理員

	// 非伺服器管理員的 cookie:網頁版就擋掉(含核心本來讓任何登入者讀的 GET /api/system/features)
	for _, c := range adminCalls {
		for name, tok := range map[string]string{"成員": amy, "別組織的管理員": zed} {
			w := browser(o, tok, c[0], c[1], c[2])
			wantCode(t, w, 403, name+" "+c[0]+" "+c[1])
			if !strings.Contains(w.Body.String(), webRouteDenied) {
				t.Fatalf("%s %s:%s", name, c[1], w.Body.String())
			}
		}
		wantCode(t, o.do(c[0], c[1], c[2]), 401, "沒登入 "+c[1])
		// web session 的 token 當 Bearer
		wantCode(t, o.do(c[0], c[1], c[2], "Authorization", "Bearer "+boss), 403, "web token 當 Bearer "+c[1])
		if c[0] == "POST" { // 伺服器管理員也要過 CSRF
			cookie := tSessionCookie + "=" + boss
			wantCode(t, o.do(c[0], c[1], c[2], "Cookie", cookie), 403, "缺 CSRF "+c[1])
			wantCode(t, o.do(c[0], c[1], c[2], "Cookie", cookie, "X-Omixor-CSRF", "1", "Origin", "https://evil.test"), 403, "別的來源 "+c[1])
		}
	}
	wantUntouched(t, o)

	// 其他伺服器管理路由照舊關閉(伺服器管理員的瀏覽器也是)
	for _, c := range [][3]string{
		{"POST", "/api/admin/users", `{"email":"n@x","role":"admin"}`}, {"GET", "/api/admin/tokens", ""},
		{"POST", "/api/admin/tokens/t_mac/revoke", `{}`}, {"GET", "/api/system/schema-check", ""}, {"POST", "/api/auth/pair", ""},
		{"GET", "/api/admin/issues/o/export", ""}, {"POST", "/api/orgs/o/delete", ""},
	} {
		w := browser(o, boss, c[0], c[1], c[2])
		wantCode(t, w, 403, c[0]+" "+c[1])
		if !strings.Contains(w.Body.String(), webRouteDenied) {
			t.Fatalf("%s:%s", c[1], w.Body.String())
		}
	}

	// 被降級的管理員:下一個請求就沒有
	u, err := o.svc.Store.UserByID("u1")
	if err != nil {
		t.Fatal(err)
	}
	u.Role = "member"
	if err := o.svc.Store.SaveUser(*u); err != nil {
		t.Fatal(err)
	}
	for _, c := range adminCalls {
		wantCode(t, browser(o, boss, c[0], c[1], c[2]), 403, "降級後 "+c[1])
	}
	wantUntouched(t, o)
}

// 不是 cookie 的身分:成員的 omx_ token、OAuth、角色憑證都由核心擋下
func TestWebServerAdminRoutesRejectOtherCredentials(t *testing.T) {
	o, _ := newWebUI(t)
	admin, err := o.svc.Authenticate("omx_mac")
	if err != nil {
		t.Fatal(err)
	}
	if err := o.svc.Store.CreateToken(model.Token{ID: "t_amy", UserID: "u2", Device: "cli", CreatedAt: model.Now(), Hash: service.HashToken("omx_amy")}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.svc.SaveAgent(admin, "o", model.Agent{ID: "bot", Name: "bot", Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.svc.AssignTask(admin, "o", service.TaskInput{AgentID: "bot", Title: "t", Instructions: "x"}); err != nil {
		t.Fatal(err)
	}
	claim, err := o.svc.ClaimTask(admin, "o", service.ClaimInput{AgentID: "bot"})
	if err != nil || claim.Credential == nil {
		t.Fatal("領不到任務", err)
	}
	agentCred := claim.Credential.AgentID + ":" + claim.Credential.Secret
	for _, c := range adminCalls {
		for name, tok := range map[string]string{"成員的 token": "omx_amy", "OAuth": "omo_anything", "角色憑證": agentCred} {
			// GET /api/system/features 核心讓任何登入的使用者讀(CLI、Mac app 用),只有成員 token 這一格是 200
			if name == "成員的 token" && c[0] == "GET" && c[1] == "/api/system/features" {
				continue
			}
			w := o.do(c[0], c[1], c[2], "Authorization", "Bearer "+tok)
			if w.Code != 401 && w.Code != 403 {
				t.Fatalf("%s %s %s:%d %s", name, c[0], c[1], w.Code, w.Body.String())
			}
		}
	}
	wantUntouched(t, o)
}

func TestWebServerAdminAllowed(t *testing.T) {
	o, f := newWebUI(t)
	// zed 的一筆 OAuth 授權(直接放進 store:撤銷要看得到列數)
	if err := o.svc.Store.PutOAuthToken(model.OAuthToken{ID: "ot_zed", Kind: model.OAuthKindAccess, Hash: []byte("zed-grant"), ClientID: o.register(), UserID: "u3",
		Org: "o2", Scope: "mcp:read", FamilyID: "fam_zed", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")
	ok := func(method, path, body string) any {
		t.Helper()
		w := browser(o, boss, method, path, body)
		wantCode(t, w, 200, method+" "+path)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s:要 no-store", path)
		}
		noCredentials(t, w, path)
		return jsonBody(t, w)["result"]
	}

	if users := ok("GET", "/api/admin/users", "").([]any); len(users) != 3 {
		t.Fatalf("使用者:%v", users)
	}
	// 撤銷 OAuth 授權
	for _, want := range []float64{1, 0} { // 第二次沒有可撤銷的
		if r := ok("POST", "/api/admin/users/oauth-revoke", `{"email":"zed@x"}`).(map[string]any); r["revoked"] != want {
			t.Fatalf("撤銷:%v", r)
		}
	}
	if x, err := o.svc.Store.OAuthTokenByHash(model.OAuthKindAccess, []byte("zed-grant")); err != nil || x.RevokedAt == nil {
		t.Fatal("授權要撤銷", err)
	}
	wantCode(t, browser(o, boss, "POST", "/api/admin/users/oauth-revoke", `{"email":"nobody@x"}`), 404, "沒有這個人")

	// 停用:對方的登入馬上失效;啟用回來;不存在的人不會被建出來;不能停用自己;disabled 必填
	wantCode(t, browser(o, zed, "GET", "/api/orgs", ""), 200, "停用前")
	ok("POST", "/api/admin/users/disable", `{"email":"zed@x","disabled":true}`)
	if !userDisabled(t, o, "u3") {
		t.Fatal("要停用")
	}
	wantCode(t, browser(o, zed, "GET", "/api/orgs", ""), 401, "停用後(session 撤銷)")
	ok("POST", "/api/admin/users/disable", `{"email":"zed@x","disabled":false}`)
	if userDisabled(t, o, "u3") {
		t.Fatal("要啟用")
	}
	wantCode(t, browser(o, zed, "GET", "/api/orgs", ""), 401, "重新啟用不能復活舊的 session")
	wantCode(t, browser(o, boss, "POST", "/api/admin/users/disable", `{"email":"nobody@x","disabled":false}`), 404, "停用不存在的人")
	if _, err := o.svc.Store.UserByEmail("nobody@x"); err == nil {
		t.Fatal("不能建出帳號")
	}
	wantCode(t, browser(o, boss, "POST", "/api/admin/users/disable", `{"email":"boss@x","disabled":true}`), 400, "停用自己")
	wantCode(t, browser(o, boss, "POST", "/api/admin/users/disable", `{"email":"zed@x"}`), 400, "沒給 disabled")

	// 系統層功能開關
	if v := ok("GET", "/api/system/features", "").(map[string]any); v["canEdit"] != true {
		t.Fatalf("canEdit:%v", v["canEdit"])
	}
	ok("POST", "/api/system/features", `{"features":{"channels":false}}`)
	if x, err := o.svc.Store.GetServerFeatures(); err != nil || x.Features["channels"] {
		t.Fatal("系統層要改到", err)
	}
	ok("POST", "/api/system/features", `{"reset":["channels"]}`)
	wantCode(t, browser(o, boss, "POST", "/api/system/features", `{"features":{"settings":false}}`), 400, "必要功能")

	// 稽核紀錄看得到上面做的事
	b, _ := json.Marshal(ok("GET", "/api/admin/audit?limit=100", ""))
	for _, want := range []string{`"oauth.revoked"`, `"user.update"`, `"system.server.features.save"`, `"email":"boss@x"`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("稽核紀錄要有 %s:%s", want, b)
		}
	}
	// 放行的只有這幾條:同一個 cookie 在別的路由照舊降級(不是成員的組織看不到)
	wantCode(t, browser(o, boss, "GET", "/api/orgs/o2/members", ""), 403, "別組織的成員清單")
}

// 管理寫入限頻;沒有權限的人不佔名額
func TestWebServerAdminThrottled(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	per, total := limitsOf(throttleServerAdmin)
	post := func(tok string) *httptest.ResponseRecorder {
		return browser(o, tok, "POST", "/api/system/features", `{"reset":["channels"]}`)
	}
	for i := 0; i < total+1; i++ {
		wantCode(t, post(amy), 403, "成員第 "+strconv.Itoa(i+1)+" 次")
	}
	for i := 0; i < per; i++ {
		wantCode(t, post(boss), 200, "管理員第 "+strconv.Itoa(i+1)+" 次")
	}
	wantCode(t, post(boss), 429, "超過上限")
	wantCode(t, browser(o, boss, "GET", "/api/system/features", ""), 200, "讀取不限頻")
}

// 能力清單:管理員專用的頁面只給伺服器管理員
func TestWebServerAdminCapabilities(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	for name, tok := range map[string]string{"管理員": boss, "成員": amy, "沒登入": ""} {
		caps := jsonBody(t, browser(o, tok, "GET", "/api/auth/web/status", ""))["capabilities"].(map[string]any)
		b, _ := json.Marshal(caps)
		for _, only := range []string{`"system"`, `"users"`, `"auth"`, `"audit"`} {
			if strings.Contains(string(b), only) != (tok == boss) {
				t.Fatalf("%s %s:%s", name, only, b)
			}
		}
		if !strings.Contains(string(b), `"integrations"`) {
			t.Fatalf("%s:MCP 位址頁大家都有:%s", name, b)
		}
	}
}

// 專案成員與倉庫連結:開給瀏覽器,權限照核心
func TestWebProjectMembersAndRepos(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x") // o 的組織管理員
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")   // o 的成員
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")   // 別組織
	admin, err := o.svc.Authenticate("omx_mac")
	if err != nil {
		t.Fatal(err)
	}
	prj, err := o.svc.CreateProject(admin, "o", service.ProjectInput{Name: "secret", Key: "SEC", Restricted: true})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/orgs/o/projects/" + prj.ID
	// 受限專案:不是成員看不到;別組織 403
	wantCode(t, browser(o, amy, "GET", base+"/members", ""), 404, "非專案成員讀")
	wantCode(t, browser(o, zed, "GET", base+"/members", ""), 403, "別組織讀")
	wantCode(t, browser(o, amy, "POST", base+"/members", `{"actor":"amy@x","role":"admin"}`), 404, "非專案成員加自己")
	wantCode(t, browser(o, amy, "POST", base+"/repos", `{"repo":"a/b"}`), 403, "成員連結 repo")

	// 組織管理員:加入、讀;一般專案成員不能改
	wantCode(t, browser(o, boss, "POST", base+"/members", `{"actor":"amy@x","role":"member"}`), 200, "加入成員")
	wantCode(t, browser(o, amy, "GET", base+"/members", ""), 200, "專案成員讀")
	wantCode(t, browser(o, amy, "POST", base+"/members", `{"actor":"boss@x"}`), 403, "專案成員加人")
	wantCode(t, browser(o, amy, "POST", base+"/members/remove", `{"actor":"amy@x"}`), 403, "專案成員移除")
	// 專案管理員可以管成員,但倉庫連結仍要組織管理員
	wantCode(t, browser(o, boss, "POST", base+"/members", `{"actor":"amy@x","role":"admin"}`), 200, "升為專案管理員")
	wantCode(t, browser(o, amy, "POST", base+"/members", `{"actor":"boss@x"}`), 200, "專案管理員加人")
	wantCode(t, browser(o, amy, "POST", base+"/repos", `{"repo":"a/b"}`), 403, "專案管理員連結 repo")
	wantCode(t, browser(o, amy, "POST", base+"/members/remove", `{"actor":"boss@x"}`), 200, "專案管理員移除")

	w := browser(o, boss, "POST", base+"/repos", `{"repo":"a/b"}`)
	wantCode(t, w, 200, "連結")
	if !strings.Contains(w.Body.String(), `"a/b"`) {
		t.Fatal(w.Body.String())
	}
	wantCode(t, browser(o, amy, "POST", base+"/repos/delete", `{"repo":"a/b"}`), 403, "成員取消連結")
	wantCode(t, browser(o, boss, "POST", base+"/repos/delete", `{"repo":"a/b"}`), 200, "取消連結")

	// CSRF;清單與單筆的連結路由不開(專案清單已經帶 repos)
	cookie := tSessionCookie + "=" + boss
	for _, p := range []string{"/members", "/members/remove", "/repos", "/repos/delete"} {
		wantCode(t, o.do("POST", base+p, `{"actor":"amy@x","repo":"a/b"}`, "Cookie", cookie), 403, "缺 CSRF "+p)
	}
	for _, p := range []string{"/api/orgs/o/projects/repos", base + "/repos", base} {
		wantCode(t, browser(o, boss, "GET", p, ""), 403, "不開放 "+p)
	}
}

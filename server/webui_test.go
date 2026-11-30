package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omixor-core/config"
	"omixor-core/model"
	"omixor-core/service"
)

// /console 畫面與瀏覽器登入(evoleap 是 httptest 假伺服器,不連真的服務)

const (
	tWebHost       = "omixor.example.test"
	tSessionCookie = "__Host-" + webSessionCookie
	tLoginCookie   = "__Host-" + webLoginCookie
)

func testUIDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{"index.html": "<!doctype html>CONSOLE-INDEX", "assets/app-abc.js": "console.log(1)"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// newWebUI 兩個組織:o(boss 是組織管理員、amy 是成員)、o2(只有 zed);boss 也是伺服器管理員但不是 o2 的成員
func newWebUI(t *testing.T) (*oaHTTP, *fakeEvoleap) {
	t.Helper()
	o := newOAHTTP(t)
	f := newFakeEvoleap(t)
	o.svc.Evoleap, o.svc.EvoleapConsole = f.srv.URL, tConsole
	st := o.svc.Store
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.CreateOrg(model.Org{ID: "o2", Name: "o2", CreatedAt: model.Now()}))
	boss, err := st.UserByID("u1")
	must(err)
	boss.Role = "admin"
	must(st.SaveUser(*boss))
	must(st.SaveUser(model.User{ID: "u2", Email: "amy@x", Role: "member", CreatedAt: model.Now()}))
	must(st.SaveMember(model.Member{Org: "o", UserID: "u2", Role: "member"}))
	must(st.SaveUser(model.User{ID: "u3", Email: "zed@x", Role: "member", CreatedAt: model.Now()}))
	must(st.SaveMember(model.Member{Org: "o2", UserID: "u3", Role: "admin"}))
	o.h = HandlerWith(o.svc, config.LoadFrom(envMap(map[string]string{"OMIXOR_PUBLIC_URL": "https://" + tWebHost, "OMIXOR_UI_DIR": testUIDir(t)}), config.Server))
	return o, f
}

func respCookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// webLogin 走完 evoleap 轉址;回傳 callback 的回應
func webLogin(t *testing.T, o *oaHTTP, f *fakeEvoleap, evoID, email string) *httptest.ResponseRecorder {
	t.Helper()
	f.mu.Lock()
	f.meUser = map[string]any{"id": evoID, "email": email, "name": email, "google": true}
	f.mu.Unlock()
	w := o.do("GET", "/api/auth/web/evoleap/start", "")
	b := respCookie(w, tLoginCookie)
	if w.Code != 303 || b == nil || b.Path != "/" || !b.HttpOnly || !b.Secure || b.SameSite != http.SameSiteLaxMode || !strings.HasPrefix(w.Header().Get("Location"), tConsole+"/login/cli?id=") {
		t.Fatalf("start:%d %v %+v", w.Code, w.Header(), b)
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || loc.Query().Get("id") == b.Value {
		t.Fatalf("綁定值要和網址上的 id 不同:%s", loc)
	}
	return o.do("GET", "/api/auth/web/evoleap/callback?id="+loc.Query().Get("id")+"&code=c1", "", "Cookie", tLoginCookie+"="+b.Value)
}

func webSessionFor(t *testing.T, o *oaHTTP, f *fakeEvoleap, evoID, email string) string {
	t.Helper()
	w := webLogin(t, o, f, evoID, email)
	c := respCookie(w, tSessionCookie)
	if w.Code != 303 || w.Header().Get("Location") != "/console/" || c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Fatalf("callback:%d %s %+v", w.Code, w.Header().Get("Location"), c)
	}
	return c.Value
}

// browser 像畫面一樣呼叫:帶 cookie;寫入帶 CSRF 標頭與同源 Origin
func browser(o *oaHTTP, tok, method, path, body string) *httptest.ResponseRecorder {
	hdr := []string{"Cookie", tSessionCookie + "=" + tok}
	if method != "GET" {
		hdr = append(hdr, "X-Omixor-CSRF", "1", "Origin", "http://example.com")
	}
	return o.do(method, path, body, hdr...)
}

func wantCode(t *testing.T, w *httptest.ResponseRecorder, code int, what string) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("%s:要 %d,得到 %d %s", what, code, w.Code, w.Body.String())
	}
}

func TestWebUIDisabled(t *testing.T) {
	o := newOAHTTP(t)
	for _, p := range []string{"/console", "/console/", "/api/auth/web/status", "/api/auth/web/evoleap/start"} {
		wantCode(t, o.do("GET", p, ""), 404, p)
	}
	res, err := o.svc.IssueWebSession("u1", "boss@x", webSessionTTL)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{webSessionCookie, tSessionCookie} {
		wantCode(t, o.do("GET", "/api/orgs", "", "Cookie", name+"="+res.Token), 401, "沒啟用畫面時不收 cookie")
	}
	// 畫面關掉後,之前發的 web session 也不能當 Bearer
	wantCode(t, o.do("GET", "/api/orgs", "", "Authorization", "Bearer "+res.Token), 403, "web token 當 Bearer")
	wantCode(t, o.do("GET", "/api/admin/users", "", "Authorization", "Bearer "+res.Token), 403, "web token 當 Bearer 管理")
	wantCode(t, o.do("POST", "/api/auth/pair", "", "Authorization", "Bearer "+res.Token), 403, "web token 當 Bearer 配對")
	wantCode(t, o.do("GET", "/api/orgs", "", "Authorization", "Bearer omx_mac"), 200, "一般 token 照舊")
}

func TestWebUIStatic(t *testing.T) {
	o, _ := newWebUI(t)
	wantCode(t, o.do("GET", "/console", ""), 308, "/console")
	for _, p := range []string{"/console/", "/console/deep/link", "/console/index.html"} {
		w := o.do("GET", p, "")
		wantCode(t, w, 200, p)
		h := w.Header()
		if !strings.Contains(w.Body.String(), "CONSOLE-INDEX") || h.Get("Cache-Control") != "no-cache" || h.Get("X-Frame-Options") != "DENY" ||
			!strings.Contains(h.Get("Content-Security-Policy"), "script-src 'self'") || h.Get("Strict-Transport-Security") == "" {
			t.Fatalf("%s:%v %s", p, h, w.Body.String())
		}
	}
	w := o.do("GET", "/console/assets/app-abc.js", "")
	wantCode(t, w, 200, "asset")
	if !strings.Contains(w.Header().Get("Cache-Control"), "immutable") || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Fatal(w.Header())
	}
	for _, p := range []string{"/console/assets/nope.js", "/console/assets/nope", "/console/x.map"} {
		wantCode(t, o.do("GET", p, ""), 404, p)
	}
}

func TestWebLoginAndLogout(t *testing.T) {
	o, f := newWebUI(t)
	st := jsonBody(t, o.do("GET", "/api/auth/web/status", ""))
	if st["mode"] != "server" || st["loggedIn"] != false {
		t.Fatal(st)
	}
	// 不在名單上:不建帳號、不發 session
	w := webLogin(t, o, f, "ev-9", "stranger@x")
	if w.Header().Get("Location") != "/console/?login_error=denied" || respCookie(w, tSessionCookie) != nil {
		t.Fatal(w.Header())
	}
	// 沒有綁定 cookie(別人的瀏覽器開回呼網址)
	w = o.do("GET", "/api/auth/web/evoleap/callback?id=abc&code=c", "")
	if w.Header().Get("Location") != "/console/?login_error=expired" || respCookie(w, tSessionCookie) != nil {
		t.Fatal(w.Header())
	}
	tok := webSessionFor(t, o, f, "ev-2", "amy@x")
	st = jsonBody(t, browser(o, tok, "GET", "/api/auth/web/status", ""))
	if st["loggedIn"] != true || st["user"].(map[string]any)["email"] != "amy@x" {
		t.Fatal(st)
	}
	if _, _, logouts := f.counts(); logouts != 2 {
		t.Fatalf("evoleap token 要撤銷:%d", logouts)
	}
	// CSRF
	c := tSessionCookie + "=" + tok
	wantCode(t, o.do("POST", "/api/orgs/o/issues", `{"title":"x"}`, "Cookie", c), 403, "缺 CSRF 標頭")
	wantCode(t, o.do("POST", "/api/orgs/o/issues", `{"title":"x"}`, "Cookie", c, "X-Omixor-CSRF", "1", "Origin", "https://evil.test"), 403, "別的來源")
	wantCode(t, o.do("POST", "/api/auth/web/logout", "", "Cookie", c), 403, "登出缺 CSRF")
	wantCode(t, browser(o, tok, "GET", "/api/orgs", ""), 200, "還在登入中")
	// token 不能當 Bearer,也不能連 MCP
	wantCode(t, o.do("GET", "/api/orgs", "", "Authorization", "Bearer "+tok), 403, "web token 當 Bearer")
	wantCode(t, o.do("POST", "/api/auth/pair", "", "Authorization", "Bearer "+tok), 403, "web token 當 Bearer 配對")
	if w = o.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, "Authorization", "Bearer "+tok); w.Code != 401 && w.Code != 403 {
		t.Fatalf("MCP:%d", w.Code)
	}
	// 使用者自己的 token(CLI)不受影響
	wantCode(t, o.do("GET", "/api/orgs", "", "Authorization", "Bearer omx_mac"), 200, "Bearer")
	wantCode(t, o.do("POST", "/api/auth/pair", "", "Authorization", "Bearer omx_mac"), 200, "Bearer 配對照舊")
	// 停用:下一個請求就失效
	u, _ := o.svc.Store.UserByID("u2")
	u.Disabled = true
	_ = o.svc.Store.SaveUser(*u)
	wantCode(t, browser(o, tok, "GET", "/api/orgs", ""), 403, "停用")
	u.Disabled = false
	_ = o.svc.Store.SaveUser(*u)
	wantCode(t, browser(o, tok, "POST", "/api/auth/web/logout", ""), 200, "登出")
	wantCode(t, browser(o, tok, "GET", "/api/orgs", ""), 401, "登出後")
}

func TestWebSessionLimitsAndIsolation(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")

	// 預設拒絕:配對、伺服器管理(開放的幾條見 webui_admin_test.go)、組織的刪除、角色憑證
	for _, c := range [][3]string{
		{"POST", "/api/auth/pair", ""}, {"GET", "/api/admin/tokens", ""},
		{"POST", "/api/admin/users", `{"email":"n@x","role":"admin"}`},
		{"POST", "/api/orgs/o/delete", ""}, // 建立與改外觀已開放(見 webui_orgs_test.go);刪除一律不開
		{"GET", "/api/system/schema-check", ""},
		{"POST", "/api/orgs/o/agent-tasks/claim", `{"agentId":"a"}`},
		{"GET", "/api/issues/o", ""}, {"GET", "/api/orgs/o/issues/export", ""},
	} {
		w := browser(o, boss, c[0], c[1], c[2])
		// GET /issues/export 和 GET /issues/{id} 同樣式比對時以較精確的 export 為準,一樣要擋
		wantCode(t, w, 403, c[0]+" "+c[1])
	}
	// 伺服器管理員在瀏覽器裡沒有跨組織權限
	var orgs struct{ Result []model.Org }
	_ = json.Unmarshal(browser(o, boss, "GET", "/api/orgs", "").Body.Bytes(), &orgs)
	if len(orgs.Result) != 1 || orgs.Result[0].ID != "o" {
		t.Fatalf("boss 的組織:%+v", orgs.Result)
	}
	wantCode(t, browser(o, boss, "GET", "/api/orgs/o2/issues", ""), 403, "boss 看 o2")

	admin, err := o.svc.Authenticate("omx_mac")
	if err != nil {
		t.Fatal(err)
	}
	prj, err := o.svc.CreateProject(admin, "o", service.ProjectInput{Name: "secret", Key: "SEC", Restricted: true})
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := o.svc.CreateIssue(admin, "o", service.IssueInput{Title: "HIDDEN-TITLE", Project: &prj.ID})
	if err != nil {
		t.Fatal(err)
	}
	// amy:寫入署本人;受限專案在清單、看板、單筆都不存在;別的組織不能讀寫
	w := browser(o, amy, "POST", "/api/orgs/o/issues", `{"title":"amy 開的","author":"boss@x"}`)
	wantCode(t, w, 200, "amy 建立")
	if !strings.Contains(w.Body.String(), `"createdBy":"amy@x"`) {
		t.Fatal(w.Body.String())
	}
	for _, p := range []string{"/api/orgs/o/issues", "/api/orgs/o/issues/board", "/api/orgs/o/projects"} {
		w = browser(o, amy, "GET", p, "")
		wantCode(t, w, 200, p)
		if s := w.Body.String(); strings.Contains(s, "HIDDEN-TITLE") || strings.Contains(s, "secret") {
			t.Fatalf("%s 洩漏:%s", p, s)
		}
	}
	for _, p := range []string{"", "/items"} {
		wantCode(t, browser(o, amy, "GET", "/api/orgs/o/issues/"+hidden.Key+p, ""), 404, "受限單筆"+p)
	}
	wantCode(t, browser(o, amy, "POST", "/api/orgs/o/issues/"+hidden.Key+"/comments", `{"text":"x"}`), 404, "受限留言")
	for _, p := range []string{"/api/orgs/o/issues", "/api/orgs/o/actors", "/api/orgs/o/agents", "/api/orgs/o/decisions"} {
		wantCode(t, browser(o, zed, "GET", p, ""), 403, "zed 讀 "+p)
	}
	wantCode(t, browser(o, zed, "POST", "/api/orgs/o/issues", `{"title":"x"}`), 403, "zed 寫")

	// 附件圖片:組織成員拿得到,別組織與沒登入拿不到
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	w = browser(o, amy, "POST", "/api/orgs/o/attachments", `{"data":"`+png+`"}`)
	wantCode(t, w, 200, "上傳")
	id := jsonBody(t, w)["result"].(map[string]any)["id"].(string)
	w = browser(o, amy, "GET", "/api/web/orgs/o/attachments/"+id, "")
	wantCode(t, w, 200, "圖片")
	if w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatal(w.Header())
	}
	wantCode(t, browser(o, zed, "GET", "/api/web/orgs/o/attachments/"+id, ""), 403, "別組織的圖片")
	wantCode(t, o.do("GET", "/api/web/orgs/o/attachments/"+id, ""), 401, "沒登入的圖片")

	// 子項領取:回應不帶角色憑證
	if _, err := o.svc.SaveAgent(admin, "o", model.Agent{ID: "bot", Name: "bot", Active: true}); err != nil {
		t.Fatal(err)
	}
	iss, err := o.svc.CreateIssue(admin, "o", service.IssueInput{Title: "有子項"})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"一", "二"} {
		if _, err := o.svc.AddItem(admin, "o", iss.Key, service.ItemInput{Title: title, Assignee: "agent:bot"}); err != nil {
			t.Fatal(err)
		}
	}
	w = browser(o, boss, "POST", "/api/orgs/o/issues/"+iss.Key+"/items/"+iss.Key+".1/claim", `{}`)
	wantCode(t, w, 200, "領取")
	if s := w.Body.String(); strings.Contains(s, "credential") || strings.Contains(s, "secret") || !strings.Contains(s, `"item"`) {
		t.Fatalf("憑證要拿掉:%s", s)
	}
	w = o.do("POST", "/api/orgs/o/issues/"+iss.Key+"/items/"+iss.Key+".2/claim", `{}`, "Authorization", "Bearer omx_mac")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "credential") {
		t.Fatalf("Bearer 領取照舊:%d %s", w.Code, w.Body.String())
	}
}

// 文件櫃、訊息頻道、事件:畫面用到的路由開放(回應不快取),其餘(改結構、匯入、局部讀寫、inbox、單筆讀)預設拒絕;受限專案照核心判斷
func TestWebSectionRoutes(t *testing.T) {
	skipIfMinimal(t)
	o, f := newWebUI(t)
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")
	admin, err := o.svc.Authenticate("omx_mac")
	if err != nil {
		t.Fatal(err)
	}
	prj, err := o.svc.CreateProject(admin, "o", service.ProjectInput{Name: "secret", Key: "SEC", Restricted: true})
	if err != nil {
		t.Fatal(err)
	}
	// ok:成功並確認回應不快取;回傳 result
	ok := func(tok, method, path, body, what string) any {
		t.Helper()
		w := browser(o, tok, method, path, body)
		wantCode(t, w, 200, what)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s:cookie 認證的回應要 no-store,得到 %q", what, w.Header().Get("Cache-Control"))
		}
		return jsonBody(t, w)["result"]
	}

	// 文件櫃:建立、讀結構、讀單篇、修改、刪除
	d := ok(amy, "POST", "/api/orgs/o/docs", `{"title":"規格","body":"內文","section":"docs","author":"boss@x"}`, "建立文件").(map[string]any)
	id := d["id"].(string)
	if d["author"] != "amy@x" {
		t.Fatalf("文件署名要是本人:%v", d["author"])
	}
	cab := ok(amy, "GET", "/api/orgs/o/cabinet", "", "讀文件櫃").(map[string]any)
	if len(cab["docs"].([]any)) != 1 {
		t.Fatalf("文件櫃:%v", cab)
	}
	ok(amy, "GET", "/api/orgs/o/docs/"+id, "", "讀單篇")
	ok(amy, "POST", "/api/orgs/o/docs/"+id, `{"title":"規格 v2"}`, "修改文件")
	ok(amy, "POST", "/api/orgs/o/docs/"+id+"/delete", "", "刪除文件")
	wantCode(t, browser(o, amy, "GET", "/api/orgs/o/docs/"+id, ""), 404, "刪除後")

	// 訊息頻道:建立、發訊息、讀訊息、標已讀、加成員、改名
	c := ok(amy, "POST", "/api/orgs/o/channels", `{"name":"general","as":"agent:bot"}`, "建立頻道").(map[string]any)
	ch := "/api/orgs/o/channels/" + c["id"].(string)
	ok(amy, "POST", ch+"/messages", `{"text":"hi"}`, "發訊息")
	if msgs := ok(amy, "GET", ch+"/messages?limit=10", "", "讀訊息").(map[string]any)["messages"].([]any); len(msgs) != 1 {
		t.Fatalf("訊息:%v", msgs)
	}
	ok(amy, "POST", ch+"/read", `{}`, "標已讀")
	ok(amy, "POST", ch+"/members", `{"add":["user:boss@x"]}`, "加成員")
	ok(amy, "POST", ch, `{"topic":"t"}`, "改主題")
	if l := ok(amy, "GET", "/api/orgs/o/channels", "", "頻道清單").([]any); len(l) != 1 {
		t.Fatalf("頻道清單:%v", l)
	}
	wantCode(t, browser(o, zed, "GET", "/api/orgs/o/channels", ""), 403, "別組織的成員讀頻道")

	// 事件:宣告、更新、清單
	inc := ok(amy, "POST", "/api/orgs/o/incidents", `{"title":"慢","sev":2,"impact":"結帳","author":"boss@x"}`, "宣告事件").(map[string]any)
	if inc["createdBy"] != "amy@x" {
		t.Fatalf("事件宣告者要是本人:%v", inc["createdBy"])
	}
	ok(amy, "POST", "/api/orgs/o/incidents/"+inc["id"].(string), `{"note":"看過了"}`, "事件註記")
	if l := ok(amy, "GET", "/api/orgs/o/incidents", "", "事件清單").([]any); len(l) != 1 {
		t.Fatalf("事件清單:%v", l)
	}
	wantCode(t, browser(o, zed, "POST", "/api/orgs/o/incidents", `{"title":"x","sev":2,"impact":"x"}`), 403, "別組織的成員宣告事件")

	// 沒開放的路由:一律 403(包含有權限的 amy)
	for _, r := range [][3]string{
		{"POST", "/api/orgs/o/cabinet/import", `{}`}, {"GET", "/api/orgs/o/docs", ""},
		{"POST", "/api/orgs/o/docs/" + id + "/edit", `{}`}, {"POST", "/api/orgs/o/docs/" + id + "/read", `{}`},
		{"GET", "/api/orgs/o/channels/inbox", ""}, {"GET", ch, ""}, {"POST", "/api/orgs/o/incidents/import", `{}`},
		{"GET", "/api/orgs/o/incidents/" + inc["id"].(string), ""},
		{"GET", "/api/orgs/o/projects/" + prj.ID, ""}, {"GET", "/api/orgs/o/projects/repos", ""}, // 專案成員與倉庫連結見 webui_admin_test.go
		{"POST", "/api/orgs/o/agent-tasks/delegate", `{}`},
	} {
		wantCode(t, browser(o, amy, r[0], r[1], r[2]), 403, "不開放 "+r[0]+" "+r[1])
	}

	// 受限專案:不是專案成員看不到它的文件櫃與文件
	rd, err := o.svc.CreateDoc(admin, "o", service.DocInput{Project: prj.ID, Title: "SECRET-DOC", Section: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, browser(o, amy, "GET", "/api/orgs/o/cabinet?project="+prj.ID, ""), 404, "受限專案的文件櫃")
	wantCode(t, browser(o, amy, "GET", "/api/orgs/o/docs/"+rd.ID, ""), 404, "受限專案的文件")
	wantCode(t, browser(o, amy, "POST", "/api/orgs/o/docs/"+rd.ID, `{"title":"x"}`), 404, "改受限專案的文件")
	wantCode(t, browser(o, amy, "POST", "/api/orgs/o/docs/"+rd.ID+"/delete", ""), 404, "刪受限專案的文件")
	wantCode(t, browser(o, amy, "POST", "/api/orgs/o/docs", `{"title":"x","section":"docs","project":"`+prj.ID+`"}`), 404, "在受限專案建文件")

	// 能力清單對得上開放的路由:有列的頁面才有後端
	w := o.do("GET", "/api/auth/web/status", "")
	caps := jsonBody(t, w)["capabilities"].(map[string]any)
	if got := fmt.Sprint(caps["sections"]); got != "[development activity pipelines infrastructure monitoring cabinet channels incidents automation settings]" {
		t.Fatalf("sections:%s", got)
	}
	if got := fmt.Sprint(caps["devTabs"]); got != "[board issues decisions repos jira]" {
		t.Fatalf("devTabs:%s", got)
	}
	if got := fmt.Sprint(caps["tabs"]); got != "map[automation:[agents dispatch help log chain facebook] incidents:[list stats] infrastructure:[gcp] monitoring:[visitors] pipelines:[voice] settings:[repos members orgs features integrations]]" {
		t.Fatalf("tabs:%s", got)
	}
}

// 改文件櫃結構、專案管理、組織鏈:只有組織管理員(核心判斷),一般成員拿 403;回應沒有憑證;其餘相關路由預設拒絕
func TestWebAdminWriteRoutes(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")
	admin, err := o.svc.Authenticate("omx_mac")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.svc.SaveAgent(admin, "o", model.Agent{ID: "bot", Name: "bot", Active: true}); err != nil {
		t.Fatal(err)
	}
	// 組織管理員成功(回應不快取、沒有憑證);成員、別組織的成員被核心拒絕
	adminOK := func(method, path, body, what string) map[string]any {
		t.Helper()
		w := browser(o, boss, method, path, body)
		wantCode(t, w, 200, what)
		noCredentials(t, w, what)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s:要 no-store", what)
		}
		return jsonBody(t, w)
	}
	denied := func(method, path, body, what string) {
		t.Helper()
		wantCode(t, browser(o, amy, method, path, body), 403, "成員 "+what)
		wantCode(t, browser(o, zed, method, path, body), 403, "別組織的成員 "+what)
	}

	// 專案:新增、修改(PUT)、刪除
	denied("POST", "/api/orgs/o/projects", `{"name":"p1"}`, "新增專案")
	p := adminOK("POST", "/api/orgs/o/projects", `{"name":"p1","key":"PA","restricted":false}`, "新增專案")["result"].(map[string]any)
	id := p["id"].(string)
	denied("PUT", "/api/orgs/o/projects/"+id, `{"name":"p2"}`, "改專案")
	if r := adminOK("PUT", "/api/orgs/o/projects/"+id, `{"name":"p2","description":"d"}`, "改專案")["result"].(map[string]any); r["name"] != "p2" {
		t.Fatalf("改專案:%v", r)
	}
	// 專案已經有文件(分專案的文件櫃)時刪不掉,核心的 409 照回
	doc := adminOK("POST", "/api/orgs/o/docs", `{"title":"t","section":"docs","project":"`+id+`"}`, "專案文件")["result"].(map[string]any)
	denied("POST", "/api/orgs/o/projects/"+id+"/delete", ``, "刪專案")
	wantCode(t, browser(o, boss, "POST", "/api/orgs/o/projects/"+id+"/delete", ""), 409, "專案還有文件")
	adminOK("POST", "/api/orgs/o/docs/"+doc["id"].(string)+"/delete", "", "刪文件")
	adminOK("POST", "/api/orgs/o/projects/"+id+"/delete", "", "刪專案")

	// 文件櫃結構:帶 expectedVersion 的樂觀鎖照核心(版本不符 409 帶 currentVersion)
	layout := `{"layout":[{"id":"docs","label":"文件","path":"","tabs":[]}],"expectedVersion":0}`
	denied("POST", "/api/orgs/o/cabinet/layout", layout, "改結構")
	if r := adminOK("POST", "/api/orgs/o/cabinet/layout", layout, "改結構"); r["layoutVersion"] == nil || len(r["result"].([]any)) != 1 {
		t.Fatalf("改結構:%v", r)
	}
	w := browser(o, boss, "POST", "/api/orgs/o/cabinet/layout", layout)
	wantCode(t, w, 409, "版本過期")
	if jsonBody(t, w)["currentVersion"] == nil {
		t.Fatalf("409 要帶 currentVersion:%s", w.Body.String())
	}

	// 組織鏈:成員讀得到、管理員才能存;別組織讀不到
	chain := `{"edges":[{"from":"user:amy@x","to":"agent:bot","label":"任務"}]}`
	denied("POST", "/api/orgs/o/chain", chain, "存組織鏈")
	wantCode(t, browser(o, zed, "GET", "/api/orgs/o/chain", ""), 403, "別組織讀組織鏈")
	adminOK("POST", "/api/orgs/o/chain", chain, "存組織鏈")
	w = browser(o, amy, "GET", "/api/orgs/o/chain", "")
	wantCode(t, w, 200, "成員讀組織鏈")
	noCredentials(t, w, "讀組織鏈")
	if !strings.Contains(w.Body.String(), "agent:bot") {
		t.Fatalf("組織鏈:%s", w.Body.String())
	}
	wantCode(t, browser(o, boss, "POST", "/api/orgs/o/chain", `{"edges":[{"from":"agent:bot","to":"agent:bot"}]}`), 400, "自環")
}

// Issue 垃圾桶:移到垃圾桶(成員)、看垃圾桶、還原與永久刪除(組織管理員)、接受與退回
func TestWebIssueTrashAndAccept(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	create := func(title string) string {
		w := browser(o, amy, "POST", "/api/orgs/o/issues", `{"title":"`+title+`"}`)
		wantCode(t, w, 200, "建立")
		return jsonBody(t, w)["result"].(map[string]any)["key"].(string)
	}
	count := func(tok, q string) int {
		w := browser(o, tok, "GET", "/api/orgs/o/issues"+q, "")
		wantCode(t, w, 200, "清單"+q)
		return len(jsonBody(t, w)["result"].([]any))
	}
	k := create("丟掉再救")
	wantCode(t, browser(o, amy, "POST", "/api/orgs/o/issues/"+k+"/delete", ""), 200, "移到垃圾桶")
	if count(amy, "") != 0 || count(boss, "?deleted=1") != 1 {
		t.Fatal("垃圾桶清單不對")
	}
	wantCode(t, browser(o, amy, "POST", "/api/orgs/o/issues/"+k+"/restore", ""), 403, "成員不能還原")
	wantCode(t, browser(o, amy, "POST", "/api/orgs/o/issues/"+k+"/purge", ""), 403, "成員不能永久刪除")
	wantCode(t, browser(o, boss, "POST", "/api/orgs/o/issues/"+k+"/restore", ""), 200, "管理員還原")
	wantCode(t, browser(o, amy, "POST", "/api/orgs/o/issues/"+k+"/delete", ""), 200, "再丟一次")
	wantCode(t, browser(o, boss, "POST", "/api/orgs/o/issues/"+k+"/purge", ""), 200, "管理員永久刪除")
	if count(boss, "?deleted=1") != 0 {
		t.Fatal("永久刪除後垃圾桶要是空的")
	}
	// 接受與退回:路由開放,結果照核心(這裡只確認不是 403 的路由拒絕;沒有交付內容時核心自己回 4xx 也算)
	k2 := create("要驗收")
	for _, r := range []string{"accept", "release"} {
		if w := browser(o, boss, "POST", "/api/orgs/o/issues/"+k2+"/"+r, ""); w.Code == 403 && strings.Contains(w.Body.String(), "網頁版的登入不能做這個操作") {
			t.Fatalf("%s 被路由擋下", r)
		}
	}
}

// 綁定密鑰由伺服器產生並記錄:自己湊一對 cookie 與 id、用網址上的 id 當 cookie、別人的密鑰、重放都不收
func TestWebLoginBinding(t *testing.T) {
	o, f := newWebUI(t)
	f.mu.Lock()
	f.meUser = map[string]any{"id": "ev-2", "email": "amy@x", "name": "amy", "google": true}
	f.mu.Unlock()
	start := func() (id, bind string) {
		w := o.do("GET", "/api/auth/web/evoleap/start", "")
		loc, _ := url.Parse(w.Header().Get("Location"))
		return loc.Query().Get("id"), respCookie(w, tLoginCookie).Value
	}
	callback := func(id, cookie, bind string) *httptest.ResponseRecorder {
		return o.do("GET", "/api/auth/web/evoleap/callback?id="+id+"&code=c1", "", "Cookie", cookie+"="+bind)
	}
	id, bind := start()
	_, other := start()
	for what, w := range map[string]*httptest.ResponseRecorder{
		"自己湊的一對":       callback("forged", tLoginCookie, "forged"),
		"id 當 cookie":  callback(id, tLoginCookie, id),
		"另一次登入的密鑰":     callback(id, tLoginCookie, other),
		"沒有前綴的 cookie": callback(id, webLoginCookie, bind),
	} {
		if w.Header().Get("Location") != "/console/?login_error=expired" || respCookie(w, tSessionCookie) != nil || respCookie(w, tLoginCookie) != nil {
			t.Fatalf("%s:%v", what, w.Header())
		}
	}
	if _, exchanges, _ := f.counts(); exchanges != 0 {
		t.Fatalf("對不上的回呼不能換 token:%d", exchanges)
	}
	// 上面的嘗試沒有弄壞進行中的登入
	w := callback(id, tLoginCookie, bind)
	if respCookie(w, tSessionCookie) == nil || respCookie(w, tLoginCookie) == nil {
		t.Fatal(w.Header())
	}
	if w = callback(id, tLoginCookie, bind); respCookie(w, tSessionCookie) != nil {
		t.Fatal("重放")
	}
}

// 本機 http 開發:cookie 沒有前綴(瀏覽器不收非 Secure 的 __Host-),路徑照舊
func TestWebCookieNames(t *testing.T) {
	u := &webUI{public: "http://127.0.0.1:8080"}
	if c := u.sessionCookie("v", 1); c.Name != webSessionCookie || c.Path != "/api" || c.Secure {
		t.Fatalf("%+v", c)
	}
	if c := u.loginCookie("v", 1); c.Name != webLoginCookie || c.Path != "/api/auth/web" || c.Secure {
		t.Fatalf("%+v", c)
	}
	u.public = "https://" + tWebHost
	for _, c := range []*http.Cookie{u.sessionCookie("v", 1), u.loginCookie("v", 1)} {
		if !strings.HasPrefix(c.Name, "__Host-") || c.Path != "/" || !c.Secure || c.Domain != "" {
			t.Fatalf("%+v", c)
		}
	}
}

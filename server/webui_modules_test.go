package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"omixor-core/api"
	"omixor-core/model"
	"omixor-core/module"
)

// 模組宣告的網頁介面(core/module/web.go)在 server 的網頁層:路由白名單、畫面能力、限頻群組、對外發布的確認與稽核

const (
	fakeBase = "/api/orgs/o/fakeplug"     // 請求用
	fakePat  = "/api/orgs/{org}/fakeplug" // 路由樣式(宣告與註冊用)
)

// fakeModule 假模組:declared 與 hidden 兩條路由都存在,只有 declared 照 web 宣告開放;publish 把 body 的 note 回給呼叫者(證明 body 被還原)
func fakeModule(web *module.WebSurface) module.Module {
	return module.Module{
		ID: "fakeplug", Name: "fakeplug", Web: web,
		Routes: func(mux *http.ServeMux, a module.API) {
			ok := a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) { a.Reply(w, "ok", nil) })
			mux.HandleFunc("GET "+fakePat+"/items", ok)
			mux.HandleFunc("POST "+fakePat+"/items", ok)
			mux.HandleFunc("GET "+fakePat+"/hidden", ok)
			mux.HandleFunc("POST "+fakePat+"/cred", ok)
			mux.HandleFunc("POST "+fakePat+"/publish", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
				var in struct{ Note string }
				if err := a.Read(r, &in); err != nil {
					a.Bad(w, err)
					return
				}
				a.Reply(w, in.Note, nil)
			}))
		},
	}
}

func fakeSurface() *module.WebSurface {
	return &module.WebSurface{
		Routes: []module.WebRoute{
			{Pattern: "GET " + fakePat + "/items", Kind: module.WebRead},
			{Pattern: "POST " + fakePat + "/items", Kind: module.WebWrite},
			{Pattern: "POST " + fakePat + "/cred", Kind: module.WebCredentialWrite, Throttle: "fake-cred"},
			{Pattern: "POST " + fakePat + "/publish", Kind: module.WebPublish, Throttle: "fake-pub"},
		},
		Caps: module.WebCaps{Sections: []string{"fakeplug"}, Tabs: map[string][]string{"settings": {"fakeplug"}}},
	}
}

func capsJSON(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	return mustJSON(jsonBody(t, w)["capabilities"])
}

// 預設發行組合的畫面能力:核心加各外掛宣告的區段與分頁,順序固定(webCapOrder;旁白多 CI/CD 區段、粉絲專頁多 AI 自動化的分頁)
func TestWebCapabilitiesDefaultDistribution(t *testing.T) {
	skipIfMinimal(t)
	const want = `{"devTabs":["board","issues","decisions","repos","jira"],` +
		`"sections":["development","activity","pipelines","infrastructure","monitoring","cabinet","channels","incidents","automation","settings"],` +
		`"tabs":{"automation":["agents","dispatch","help","log","chain","facebook"],"incidents":["list","stats"],"infrastructure":["gcp"],"monitoring":["visitors"],"pipelines":["voice"],"settings":["repos","members","orgs","features","integrations"]}}`
	if b := mustJSON(webCapabilities(false)); b != want {
		t.Fatalf("capabilities 變了:\n%s\n要是\n%s", b, want)
	}
}

// 預設發行組合的路由白名單:integrations 宣告的路由在(讀與寫),憑證路由是核心內建的(不是模組宣告的)
func TestWebRouteSetDefaultDistribution(t *testing.T) {
	skipIfMinimal(t)
	set := newWebRouteSet()
	const integ = "/api/orgs/{org}/integrations"
	for pat, kind := range map[string]module.WebKind{
		"GET " + integ + "/github/overview": module.WebRead, "GET " + integ + "/gcp/logs": module.WebRead,
		"POST " + integ + "/github/import": module.WebWrite, "POST " + integ + "/gcp/settings": module.WebWrite,
		"GET " + integ + "/credentials": module.WebRead, "POST " + integ + "/credentials/{kind}": module.WebCredentialWrite,
		"POST " + integ + "/credentials/{kind}/test": module.WebCredentialWrite, "POST /api/orgs": module.WebWrite,
	} {
		if r, ok := set[pat]; !ok || r.Kind != kind {
			t.Fatalf("%s:%+v", pat, r)
		}
	}
	if set["POST "+integ+"/credentials/{kind}"].Throttle != throttleCredentialWrite || set[orgCreatePattern].Throttle != throttleOrgCreate {
		t.Fatal("內建限頻群組名稱不對")
	}
	for _, r := range module.WebRoutes() {
		if strings.Contains(r.Pattern, "/credentials") {
			t.Fatalf("憑證路由是核心的,不能由模組宣告:%s", r.Pattern)
		}
	}
	for pat := range set {
		for _, bad := range []string{"/api/admin", "claim-next", "worker", "pair", "agents-import"} {
			if strings.Contains(pat, bad) && !slices.Contains(serverAdminPatterns, pat) { // 管理路由的清單見 webui_admin_test.go
				t.Fatalf("白名單不能有 %s", pat)
			}
		}
	}
}

// (a) 模組宣告的路由,網頁登入的 cookie 能用;沒宣告的(即使路由存在)403;畫面能力跟著出現
func TestWebModuleDeclaredRoutes(t *testing.T) {
	skipIfMinimal(t)
	module.RegisterForTest(t, fakeModule(fakeSurface()))
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	wantCode(t, browser(o, boss, "GET", fakeBase+"/items", ""), 200, "宣告的讀")
	wantCode(t, browser(o, boss, "POST", fakeBase+"/items", `{}`), 200, "宣告的寫")
	wantCode(t, browser(o, boss, "GET", fakeBase+"/hidden", ""), 403, "存在但沒宣告的路由")
	wantCode(t, o.do("POST", fakeBase+"/items", `{}`, "Cookie", tSessionCookie+"="+boss), 403, "寫入沒帶 CSRF 標頭")
	wantCode(t, o.do("GET", fakeBase+"/hidden", "", "Authorization", "Bearer omx_mac"), 200, "omx_ token 不受白名單限制")
	got := capsJSON(t, o.do("GET", "/api/auth/web/status", ""))
	for _, want := range []string{`"sections":["development","activity","pipelines","infrastructure","monitoring","cabinet","channels","incidents","automation","settings","fakeplug"]`, `"settings":["repos","members","orgs","features","integrations","fakeplug"]`} {
		if !strings.Contains(got, want) {
			t.Fatalf("能力清單要含 %s:%s", want, got)
		}
	}
}

// (b) 同一個模組沒編進來:路由不存在、畫面能力沒有;編進來但沒宣告 Web:路由存在但瀏覽器 cookie 一律 403
func TestWebModuleAbsentOrUndeclared(t *testing.T) {
	o, f := newWebUI(t) // 沒註冊假模組
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	wantCode(t, browser(o, boss, "GET", fakeBase+"/items", ""), 404, "模組不在:路由不存在")
	if got := capsJSON(t, o.do("GET", "/api/auth/web/status", "")); strings.Contains(got, "fakeplug") {
		t.Fatalf("模組不在,能力清單不能有它:%s", got)
	}

	module.RegisterForTest(t, fakeModule(nil))
	o2, f2 := newWebUI(t)
	boss2 := webSessionFor(t, o2, f2, "ev-1", "boss@x")
	wantCode(t, browser(o2, boss2, "GET", fakeBase+"/items", ""), 403, "沒宣告 Web 的模組:預設拒絕")
	wantCode(t, browser(o2, boss2, "POST", fakeBase+"/publish", `{"confirm":true}`), 403, "沒宣告 Web 的模組:寫入也拒絕")
	if got := capsJSON(t, o2.do("GET", "/api/auth/web/status", "")); strings.Contains(got, "fakeplug") {
		t.Fatalf("沒宣告能力:%s", got)
	}
}

// 核心內建與模組宣告的路由重複是程式錯誤
func TestWebRouteSetDuplicatePanics(t *testing.T) {
	s := fakeSurface()
	s.Routes = append(s.Routes[:0:0], module.WebRoute{Pattern: "GET /api/orgs/{org}/issues", Kind: module.WebRead})
	module.RegisterForTest(t, fakeModule(s))
	defer func() {
		if recover() == nil {
			t.Fatal("要 panic")
		}
	}()
	newWebRouteSet()
}

// publishHarness 只掛核心 API 與網頁 session 的限制(含稽核),用來測 WebPublish;audit 為 nil = 沒接稽核
type publishHarness struct {
	h     http.Handler
	token string
	mu    sync.Mutex
	logs  []string
}

func newPublishHarness(t *testing.T, withAuditSink bool) *publishHarness {
	t.Helper()
	o := newOAHTTP(t)
	module.RegisterForTest(t, fakeModule(fakeSurface()))
	res, err := o.svc.IssueWebSession("u1", "boss@x", webSessionTTL)
	if err != nil {
		t.Fatal(err)
	}
	ph := &publishHarness{token: res.Token}
	opts := []sessionOption{}
	if withAuditSink {
		opts = append(opts, withAudit(func(p *model.Principal, action, org string, detail map[string]any) {
			ph.mu.Lock()
			defer ph.mu.Unlock()
			ph.logs = append(ph.logs, fmt.Sprintf("%s|%s|%s|%v|browser=%v", p.User.ID, action, org, detail["route"], p.Browser))
		}))
	}
	core := api.New(o.svc)
	core.Session = coreSession(webSessionCookie, newWriteThrottle(), opts...)
	ph.h = core.Handler()
	return ph
}

func (ph *publishHarness) post(path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Cookie", webSessionCookie+"="+ph.token)
	r.Header.Set("X-Omixor-CSRF", "1")
	w := httptest.NewRecorder()
	ph.h.ServeHTTP(w, r)
	return w
}

// (d) WebPublish:body 要帶 confirm: true(否則 400,處理函式沒跑、不計稽核);放行時 body 完整還原、記一筆稽核
func TestWebPublishNeedsConfirmAndAudits(t *testing.T) {
	ph := newPublishHarness(t, true)
	for _, body := range []string{``, `{}`, `{"note":"x"}`, `{"confirm":false,"note":"x"}`, `{"confirm":"true"}`, `not json`, `[true]`} {
		wantCode(t, ph.post(fakeBase+"/publish", body), 400, "缺 confirm:"+body)
	}
	if len(ph.logs) != 0 {
		t.Fatalf("被拒絕的不能記稽核:%v", ph.logs)
	}
	w := ph.post(fakeBase+"/publish", `{"confirm":true,"note":"hello"}`)
	wantCode(t, w, 200, "有 confirm")
	if !strings.Contains(w.Body.String(), "hello") {
		t.Fatalf("body 要還原給處理函式:%s", w.Body.String())
	}
	if len(ph.logs) != 1 || ph.logs[0] != "u1|web.publish|o|POST "+fakePat+"/publish|browser=true" {
		t.Fatalf("稽核:%v", ph.logs)
	}
	// 非發布的寫入不要求 confirm
	wantCode(t, ph.post(fakeBase+"/items", `{}`), 200, "一般寫入")
	// body 太大:拒絕
	wantCode(t, ph.post(fakeBase+"/publish", `{"confirm":true,"note":"`+strings.Repeat("a", maxConfirmBody)+`"}`), 400, "body 太大")
}

// 沒接稽核就不放行對外發布(fail closed)
func TestWebPublishWithoutAuditRefused(t *testing.T) {
	ph := newPublishHarness(t, false)
	wantCode(t, ph.post(fakeBase+"/publish", `{"confirm":true}`), 503, "沒稽核")
	wantCode(t, ph.post(fakeBase+"/items", `{}`), 200, "其他路由不受影響")
}

// (e) 限頻群組各自計數:模組的發布群組、憑證群組互不佔名額,也不影響內建的憑證與建立組織群組
func TestWebModuleThrottleGroupsIndependent(t *testing.T) {
	groupLimits["fake-pub"] = [2]int{2, 100}
	groupLimits["fake-cred"] = [2]int{1, 100}
	t.Cleanup(func() { delete(groupLimits, "fake-pub"); delete(groupLimits, "fake-cred") })
	ph := newPublishHarness(t, true)
	for i := 0; i < 2; i++ {
		wantCode(t, ph.post(fakeBase+"/publish", `{"confirm":true}`), 200, "發布名額內")
	}
	wantCode(t, ph.post(fakeBase+"/publish", `{"confirm":true}`), 429, "發布超過上限")
	wantCode(t, ph.post(fakeBase+"/publish", `{}`), 400, "缺 confirm 先擋,不會變 429 也不佔名額")
	wantCode(t, ph.post(fakeBase+"/cred", `{}`), 200, "憑證群組有自己的名額")
	wantCode(t, ph.post(fakeBase+"/cred", `{}`), 429, "憑證群組超過上限")
	wantCode(t, ph.post(fakeBase+"/items", `{}`), 200, "沒群組的寫入不限頻")
	if n := len(ph.logs); n != 2 {
		t.Fatalf("只有放行的發布記稽核:%d", n)
	}
}

// 網頁畫面的資料層會打的路由要在白名單裡:這裡把預設發行組合的白名單寫成檔案,web 的 contract 測試(serverRoutes.test.ts)拿它比對。
// 改了白名單:UPDATE_WEB_ROUTES=1 go test -run TestWebRoutesFile . 重寫
func TestWebRoutesFile(t *testing.T) {
	skipIfMinimal(t)
	const path = "../web/contract/webRoutes.json"
	b, err := json.MarshalIndent(slices.Sorted(maps.Keys(newWebRouteSet())), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want := string(b) + "\n"
	if os.Getenv("UPDATE_WEB_ROUTES") == "1" {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("%s 和白名單不一致,請用 UPDATE_WEB_ROUTES=1 go test -run TestWebRoutesFile . 重寫(%v)", path, err)
	}
}

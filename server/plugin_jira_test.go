package server

import (
	"strings"
	"testing"

	"omixor-core/model"
	"omixor-core/module"
)

// Jira 外掛的網頁介面(core/module/web.go 宣告)在 server 的網頁層:
// 預設發行組合(編進 jira)白名單有它的 4 條路由、畫面能力有開發進度 › Jira、瀏覽器 cookie 的寫入要 CSRF;
// 最小組合(沒編進來)白名單與能力都沒有它、路由不存在。同一個檔案兩種組合都跑,依 module.Has 判斷預期。
func TestWebJiraSurface(t *testing.T) {
	const j = "/api/orgs/{org}/integrations/jira"
	want := map[string]module.WebKind{
		"GET " + j + "/settings": module.WebRead, "GET " + j + "/projects": module.WebRead,
		"POST " + j + "/settings": module.WebWrite, "POST " + j + "/import": module.WebWrite,
	}
	set := newWebRouteSet()
	caps := mustJSON(webCapabilities(false))
	present := module.Has("jira")
	for pat, kind := range want {
		r, ok := set[pat]
		if ok != present || (ok && r.Kind != kind) {
			t.Fatalf("%s:在白名單 %v(預期 %v)%+v", pat, ok, present, r)
		}
	}
	if has := strings.Contains(caps, `"jira"`); has != present {
		t.Fatalf("能力清單含 jira = %v,預期 %v:%s", has, present, caps)
	}
	_, feat := model.FeatureByKey("development.jira")
	if feat != present {
		t.Fatalf("功能 development.jira 登記 = %v,預期 %v", feat, present)
	}
	for pat := range set {
		if strings.Contains(pat, "/integrations/jira") && !present {
			t.Fatalf("沒編進 jira,白名單不能有 %s", pat)
		}
	}

	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	// 沒編進來:路由不存在(404);編進來:模組的路由在,瀏覽器 cookie 讀得到(不論組織權限結果),
	// 寫入沒帶 CSRF 標頭一律 403(寫入帶了才會進到處理函式:這裡的網頁登入不是組織管理員,所以是核心的 403,不是 404)
	read := browser(o, boss, "GET", "/api/orgs/o/integrations/jira/settings", "")
	post := browser(o, boss, "POST", "/api/orgs/o/integrations/jira/settings", `{"baseUrl":"https://x.example.com"}`)
	noCSRF := o.do("POST", "/api/orgs/o/integrations/jira/settings", `{"baseUrl":"https://x.example.com"}`, "Cookie", tSessionCookie+"="+boss)
	if !present {
		wantCode(t, read, 404, "沒編進 jira:讀")
		wantCode(t, post, 404, "沒編進 jira:寫")
		return
	}
	if read.Code == 404 || post.Code == 404 {
		t.Fatalf("編進 jira 路由要在:%d %d", read.Code, post.Code)
	}
	wantCode(t, noCSRF, 403, "寫入沒帶 CSRF 標頭")
	for _, w := range []string{read.Body.String(), post.Body.String()} {
		if strings.Contains(w, errWebRoute.Msg) {
			t.Fatalf("宣告的路由不該被網頁層擋:%s", w)
		}
	}
}

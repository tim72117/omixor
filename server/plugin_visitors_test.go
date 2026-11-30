package server

import (
	"strings"
	"testing"

	"omixor-core/module"
)

// 外掛 visitors 的網頁介面(沒有 build tag:預設發行組合有、最小組合(-tags omixor_minimal)沒有,同一份斷言依 module.Has 分支):
// 瀏覽器 cookie 能用的路由、畫面能力(監控 › 網站訪客)、組織憑證種類 visitors。
// 模組本身的行為(憑證驗證、設定、統計、工具、快取)在 core/modules/visitors 測。

const visitorsBase = "/api/orgs/o/integrations/visitors"

func TestVisitorsWebSurface(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	caps := capsJSON(t, o.do("GET", "/api/auth/web/status", ""))
	creds := browser(o, boss, "GET", "/api/orgs/o/integrations/credentials", "")

	if !module.Has("visitors") {
		// 最小組合:路由不存在、畫面能力沒有監控區段、憑證種類沒登記
		for _, p := range []string{"/settings", "/overview"} {
			wantCode(t, browser(o, boss, "GET", visitorsBase+p, ""), 404, "最小組合沒有 visitors 路由 "+p)
		}
		wantCode(t, browser(o, boss, "POST", visitorsBase+"/settings", `{}`), 404, "最小組合沒有 visitors 設定")
		if strings.Contains(caps, `"monitoring"`) || strings.Contains(caps, "visitors") {
			t.Fatalf("最小組合的能力清單不該有監控與 visitors:%s", caps)
		}
		if strings.Contains(creds.Body.String(), `"visitors"`) {
			t.Fatalf("最小組合沒有 visitors 憑證種類:%s", creds.Body.String())
		}
		return
	}

	// 預設組合:宣告的讀與寫路由瀏覽器 cookie 都能用(寫入帶 CSRF 與 Origin,browser 已處理)
	wantCode(t, browser(o, boss, "GET", visitorsBase+"/settings", ""), 200, "讀設定")
	wantCode(t, browser(o, boss, "GET", visitorsBase+"/overview", ""), 403, "功能預設是關的")
	wantCode(t, browser(o, boss, "POST", "/api/orgs/o/system", `{"features":{"monitoring.visitors":true}}`), 200, "開功能")
	wantCode(t, browser(o, boss, "GET", visitorsBase+"/overview", ""), 409, "還沒設網址:路由在,回 409")
	wantCode(t, browser(o, boss, "POST", visitorsBase+"/settings", `{"baseUrl":"https://site.example.com","name":"Site"}`), 200, "寫設定")
	wantCode(t, browser(o, boss, "POST", visitorsBase+"/settings", `{"baseUrl":"http://site.example.com"}`), 400, "只收 https")
	wantCode(t, o.do("POST", visitorsBase+"/settings", `{}`, "Cookie", tSessionCookie+"="+boss), 403, "寫入沒帶 CSRF 標頭")
	wantCode(t, o.do("GET", visitorsBase+"/overview", ""), 401, "沒登入")
	// 畫面能力:監控區段與 visitors 分頁
	for _, want := range []string{`"monitoring"`, `"monitoring":["visitors"]`} {
		if !strings.Contains(caps, want) {
			t.Fatalf("能力清單要含 %s:%s", want, caps)
		}
	}
	// 憑證種類 visitors 已登記(憑證路由是核心的,由 server 內建清單開放)
	wantCode(t, creds, 200, "讀憑證狀態")
	if !strings.Contains(creds.Body.String(), `"kind":"visitors"`) {
		t.Fatalf("憑證種類要有 visitors:%s", creds.Body.String())
	}
}

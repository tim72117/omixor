package server

import (
	"strings"
	"testing"

	"omixor-core/model"
	"omixor-core/module"
)

// 外掛 facebook 的網頁介面(沒有 build tag:預設發行組合有、最小組合(-tags omixor_minimal)沒有,同一份斷言依 module.Has 分支):
// 瀏覽器 cookie 能用的路由與種類(發佈與取消排程是 WebPublish + 限流群組)、畫面能力(AI 自動化 › 粉絲專頁)、組織憑證種類 facebook、
// 發佈在網頁層要求 confirm,而且只有網頁登入的組織管理員能做。模組本身的行為(憑證驗證、讀取快取、草稿、發佈、工具)在 core/modules/facebook 測。

const fbBase = "/api/orgs/o/integrations/facebook"

func TestFacebookWebSurface(t *testing.T) {
	const pat = "/api/orgs/{org}/integrations/facebook/"
	want := map[string]module.WebKind{
		"GET " + pat + "settings": module.WebRead, "GET " + pat + "pages": module.WebRead, "GET " + pat + "posts": module.WebRead,
		"GET " + pat + "insights": module.WebRead, "GET " + pat + "scheduled": module.WebRead, "GET " + pat + "drafts": module.WebRead,
		"GET " + pat + "drafts/{id}": module.WebRead,
		"POST " + pat + "settings":   module.WebWrite, "POST " + pat + "drafts": module.WebWrite, "POST " + pat + "drafts/{id}/delete": module.WebWrite,
		"POST " + pat + "drafts/{id}/publish": module.WebPublish, "POST " + pat + "drafts/{id}/resolve": module.WebPublish, "POST " + pat + "scheduled/{id}/cancel": module.WebPublish,
		"GET " + pat + "connect": module.WebRead, "POST " + pat + "connect": module.WebCredentialWrite, "POST " + pat + "connect/finish": module.WebCredentialWrite,
	}
	set := newWebRouteSet()
	caps := mustJSON(webCapabilities(false))
	present := module.Has("facebook")
	for p, kind := range want {
		r, ok := set[p]
		if ok != present || (ok && r.Kind != kind) {
			t.Fatalf("%s:在白名單 %v(預期 %v)%+v", p, ok, present, r)
		}
		if ok && kind == module.WebPublish && r.Throttle != "facebook-publish" {
			t.Fatalf("%s:發佈類路由要有限流群組 facebook-publish:%+v", p, r)
		}
	}
	for p := range set {
		if strings.Contains(p, "/integrations/facebook") && !present {
			t.Fatalf("沒編進 facebook,白名單不能有 %s", p)
		}
	}
	if has := strings.Contains(caps, `"facebook"`); has != present {
		t.Fatalf("能力清單含 facebook = %v,預期 %v:%s", has, present, caps)
	}
	if _, ok := model.FeatureByKey("automation.facebook"); ok != present {
		t.Fatalf("功能 automation.facebook 登記 = %v,預期 %v", ok, present)
	}
}

func TestFacebookBrowserRoutes(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	creds := browser(o, boss, "GET", "/api/orgs/o/integrations/credentials", "")
	const draftID = "00000000-0000-4000-8000-000000000000"

	if !module.Has("facebook") {
		wantCode(t, browser(o, boss, "GET", fbBase+"/pages", ""), 404, "最小組合沒有 facebook 路由")
		wantCode(t, browser(o, boss, "POST", fbBase+"/drafts/"+draftID+"/publish", `{"confirm":true}`), 404, "最小組合沒有發佈路由")
		if strings.Contains(creds.Body.String(), `"facebook"`) {
			t.Fatalf("最小組合沒有 facebook 憑證種類:%s", creds.Body.String())
		}
		return
	}
	// 讀:成員在還沒設憑證時是 409(路由在、模組處理);沒登入 401
	// (這個測試環境沒設憑證加密金鑰,所以是 503;有金鑰才是 409:兩者都表示路由在、請求進到模組)
	if c := browser(o, amy, "GET", fbBase+"/pages", "").Code; c != 409 && c != 503 {
		t.Fatalf("讀專頁:要進到模組(409 或 503),得到 %d", c)
	}
	wantCode(t, browser(o, boss, "GET", fbBase+"/settings", ""), 200, "讀設定")
	wantCode(t, o.do("GET", fbBase+"/pages", ""), 401, "沒登入")
	// 憑證種類 facebook 已登記(憑證路由是核心的)
	wantCode(t, creds, 200, "讀憑證狀態")
	if !strings.Contains(creds.Body.String(), `"kind":"facebook"`) {
		t.Fatalf("憑證種類要有 facebook:%s", creds.Body.String())
	}
	// 發佈與取消排程:網頁層先要求 confirm(400,處理函式沒跑);有 confirm 才到模組,成員是 403、管理員過了網頁層與權限才到草稿(不存在 404)
	for _, p := range []string{"/drafts/" + draftID + "/publish", "/scheduled/1_2/cancel"} {
		wantCode(t, browser(o, boss, "POST", fbBase+p, `{}`), 400, "管理員缺 confirm "+p)
		wantCode(t, browser(o, amy, "POST", fbBase+p, `{}`), 400, "成員缺 confirm "+p)
		wantCode(t, browser(o, amy, "POST", fbBase+p, `{"confirm":true}`), 403, "成員有 confirm 也不行 "+p)
		wantCode(t, o.do("POST", fbBase+p, `{"confirm":true}`, "Cookie", tSessionCookie+"="+boss), 403, "沒帶 CSRF 標頭 "+p)
	}
	// omx_ token(代理、CLI)就算是組織管理員、帶 confirm 也不能對 Facebook 寫入
	for _, p := range []string{"/drafts/" + draftID + "/publish", "/scheduled/1_2/cancel"} {
		wantCode(t, o.do("POST", fbBase+p, `{"confirm":true,"page":"1"}`, "Authorization", "Bearer omx_mac"), 403, "omx_ token "+p)
	}
	wantCode(t, browser(o, boss, "POST", fbBase+"/drafts/not-a-draft/publish", `{"confirm":true}`), 404, "管理員有 confirm:過了網頁層與權限,到模組的草稿查詢(id 格式不對 404)")
	// 一般寫入(存草稿)不要求 confirm;沒設憑證 409
	if c := browser(o, amy, "POST", fbBase+"/drafts", `{"message":"x"}`).Code; c != 409 && c != 503 {
		t.Fatalf("存草稿(沒憑證):要進到模組(409 或 503),得到 %d", c)
	}
	// 畫面能力:AI 自動化區段多一個 facebook 分頁
	caps := capsJSON(t, o.do("GET", "/api/auth/web/status", ""))
	if !strings.Contains(caps, `"facebook"`) || !strings.Contains(caps, `"automation"`) {
		t.Fatalf("能力清單要有 automation 與 facebook:%s", caps)
	}
}

// 發佈與取消排程在網頁層:被擋的(缺 confirm)不記稽核;放行的記 web.publish;兩條路由共用限頻群組 facebook-publish
func TestFacebookPublishThrottleAndAudit(t *testing.T) {
	skipIfMinimal(t)
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	// 不是 UUID 的草稿 id:過了網頁層與權限後,模組不查資料表就回 404
	publish, cancel := fbBase+"/drafts/not-a-draft/publish", fbBase+"/scheduled/1_2/cancel"
	wantCode(t, browser(o, boss, "POST", publish, `{}`), 400, "缺 confirm")
	if n := webPublishLogs(t, o); n != 0 {
		t.Fatalf("被擋的請求不該記稽核:%d", n)
	}
	wantPublishThrottled(t, o, boss, publish, 404, 0)
	wantCode(t, browser(o, boss, "POST", cancel, `{"confirm":true}`), 429, "取消排程和發佈同一個限頻群組")
	wantCode(t, browser(o, boss, "GET", fbBase+"/settings", ""), 200, "讀取不限頻")
}

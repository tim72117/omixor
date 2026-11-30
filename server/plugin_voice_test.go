package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"omixor-core/module"
	"omixor-core/store"
)

// 外掛 voice(旁白發佈)的網頁介面(沒有 build tag:預設發行組合有、最小組合(-tags omixor_minimal)沒有,同一份斷言依 module.Has 分支):
// 瀏覽器 cookie 能用的路由、畫面能力(CI/CD › 旁白發佈)、組織憑證種類 voice、畫面的 CSP 開放試聽音檔的主機;
// 以及發佈經過網頁層的規則(confirm、限頻、稽核)。
// 模組本身的行為(代理協定、設定、憑證驗證、diff、發佈與讀回、工具)在 core/modules/voice 測。

const voiceBase = "/api/orgs/o/integrations/voice"

func TestVoiceWebSurface(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	caps := capsJSON(t, o.do("GET", "/api/auth/web/status", ""))
	creds := browser(o, boss, "GET", "/api/orgs/o/integrations/credentials", "")
	page := o.do("GET", "/console/", "")

	if !module.Has("voice") {
		// 最小組合:路由不存在、畫面能力沒有 pipelines 區段、憑證種類沒登記
		for _, p := range []string{"/settings", "/jobs", "/jobs/x"} {
			wantCode(t, browser(o, boss, "GET", voiceBase+p, ""), 404, "最小組合沒有 voice 路由 "+p)
		}
		for _, p := range []string{"/settings", "/jobs", "/jobs/x/cancel", "/jobs/x/retry", "/jobs/x/discard", "/jobs/x/publish", "/agent/next", "/agent/jobs/x/report"} {
			wantCode(t, browser(o, boss, "POST", voiceBase+p, `{"confirm":true}`), 404, "最小組合沒有 voice 路由 "+p)
		}
		if strings.Contains(caps, `"pipelines"`) || strings.Contains(caps, "voice") {
			t.Fatalf("最小組合的能力清單不該有 pipelines 與 voice:%s", caps)
		}
		if strings.Contains(creds.Body.String(), `"voice"`) {
			t.Fatalf("最小組合沒有 voice 憑證種類:%s", creds.Body.String())
		}
		return
	}

	// 預設組合:宣告的路由在白名單(讀、寫、發佈的分類正確);代理路由不在
	set := newWebRouteSet()
	const b = "/api/orgs/{org}/integrations/voice"
	for pat, kind := range map[string]module.WebKind{
		"GET " + b + "/settings": module.WebRead, "GET " + b + "/jobs": module.WebRead, "GET " + b + "/jobs/{id}": module.WebRead,
		"POST " + b + "/settings": module.WebWrite, "POST " + b + "/jobs": module.WebWrite, "POST " + b + "/jobs/{id}/cancel": module.WebWrite,
		"POST " + b + "/jobs/{id}/retry": module.WebWrite, "POST " + b + "/jobs/{id}/discard": module.WebWrite,
		"POST " + b + "/jobs/{id}/publish": module.WebPublish,
	} {
		if r, ok := set[pat]; !ok || r.Kind != kind {
			t.Fatalf("%s:%+v(要 %v)", pat, r, kind)
		}
	}
	if set["POST "+b+"/jobs/{id}/publish"].Throttle != "voice-publish" {
		t.Fatalf("發佈要有限頻群組:%+v", set["POST "+b+"/jobs/{id}/publish"])
	}
	for pat := range set {
		if strings.Contains(pat, "/voice/agent/") {
			t.Fatalf("代理路由不能開放給瀏覽器:%s", pat)
		}
	}
	// 設定(讀寫)不需要資料表;其他路由的行為在 TestVoiceFlowThroughWebLayer
	wantCode(t, browser(o, boss, "GET", voiceBase+"/settings", ""), 200, "讀設定")
	wantCode(t, browser(o, boss, "POST", voiceBase+"/settings", `{"baseUrl":"https://site.example.com","bucket":"shuttle-voice"}`), 200, "寫設定")
	wantCode(t, browser(o, boss, "POST", voiceBase+"/settings", `{"baseUrl":"http://site.example.com"}`), 400, "只收 https")
	wantCode(t, o.do("POST", voiceBase+"/settings", `{}`, "Cookie", tSessionCookie+"="+boss), 403, "寫入沒帶 CSRF 標頭")
	wantCode(t, o.do("GET", voiceBase+"/jobs", ""), 401, "沒登入")
	// 畫面能力:pipelines 區段與 voice 分頁
	for _, want := range []string{`"pipelines"`, `"pipelines":["voice"]`} {
		if !strings.Contains(caps, want) {
			t.Fatalf("能力清單要含 %s:%s", want, caps)
		}
	}
	// 憑證種類 voice 已登記(憑證路由是核心的,由 server 內建清單開放)
	wantCode(t, creds, 200, "讀憑證狀態")
	if !strings.Contains(creds.Body.String(), `"kind":"voice"`) {
		t.Fatalf("憑證種類要有 voice:%s", creds.Body.String())
	}
	// CSP:試聽音檔直接從 storage.googleapis.com 播放(只開放 media-src,不放寬其他)
	csp := page.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "media-src 'self' https://storage.googleapis.com;") || strings.Contains(csp, "script-src 'self' https://") || strings.Contains(csp, "connect-src 'self' https://") {
		t.Fatalf("CSP:%s", csp)
	}
}

// 發佈經過網頁層:body 要 confirm: true(400,處理函式沒跑、不記稽核)、限頻群組 voice-publish、放行時稽核 web.publish;
// omx_ token 與成員都不能發佈;代理路由瀏覽器碰不到、omx_ token 可以(整條代理流程走真的 server 路由)
func TestVoiceFlowThroughWebLayer(t *testing.T) {
	skipIfMinimal(t)
	o, f := newWebUI(t)
	pg := o.svc.Store.(*store.PG)
	if err := module.Migrate(context.Background(), pg, t.Logf); err != nil {
		t.Fatal(err)
	}
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	omx := []string{"Authorization", "Bearer omx_mac"}
	post := func(who, path, body string) int { return browser(o, who, "POST", voiceBase+path, body).Code }

	// 功能預設關:管理員先打開,才能送工作
	wantCode(t, browser(o, boss, "POST", strings.TrimSuffix(voiceBase, "/integrations/voice")+"/system", `{"features":{"pipelines.voice":true}}`), 200, "開功能")
	// 送出(組織管理員在瀏覽器);成員 403
	script := "web/src/content/live/launch/2.1.voice.json"
	w := browser(o, boss, "POST", voiceBase+"/jobs", `{"kind":"batch","script":"`+script+`"}`)
	wantCode(t, w, 200, "送出工作")
	var enq struct{ Result struct{ ID string } }
	if err := json.Unmarshal(w.Body.Bytes(), &enq); err != nil || enq.Result.ID == "" {
		t.Fatalf("%s", w.Body.String())
	}
	id := enq.Result.ID
	if c := post(amy, "/jobs", `{"kind":"batch","script":"`+script+`"}`); c != 403 {
		t.Fatalf("成員送工作:%d", c)
	}
	wantCode(t, browser(o, amy, "GET", voiceBase+"/jobs", ""), 200, "成員讀清單")

	// 代理路由:瀏覽器 403(不在白名單),omx_ token 走完 領 → 回報 done
	for _, p := range []string{"/agent/next", "/agent/jobs/" + id + "/report"} {
		wantCode(t, browser(o, boss, "POST", voiceBase+p, `{"agent":"a","state":"running"}`), 403, "瀏覽器碰代理路由 "+p)
	}
	wantCode(t, o.do("POST", voiceBase+"/agent/next", `{"agent":"laptop","caps":["batch"]}`, omx...), 200, "代理領工作")
	after := "{\"clips\":{\"hi\":{\"file\":\"a.mp3\",\"ms\":1}}}\n"
	sum := sha256.Sum256([]byte(after))
	file, _ := json.Marshal(map[string]any{"path": script, "after": after, "sha256": hex.EncodeToString(sum[:])})
	done := `{"state":"done","message":"ok","result":{"files":[` + string(file) + `],"audio":[{"segment":"s","url":"https://storage.googleapis.com/b/a.mp3","seconds":1}]}}`
	wantCode(t, o.do("POST", voiceBase+"/agent/jobs/"+id+"/report", done, omx...), 200, "代理回報完成")
	w = browser(o, boss, "GET", voiceBase+"/jobs/"+id, "")
	wantCode(t, w, 200, "詳情")
	if !strings.Contains(w.Body.String(), `"state":"review"`) || !strings.Contains(w.Body.String(), `"diff"`) {
		t.Fatalf("%s", w.Body.String())
	}

	publish := "/jobs/" + id + "/publish"
	// 沒有 confirm:網頁層 400,不記稽核
	for _, body := range []string{``, `{}`, `{"confirm":false}`} {
		if c := post(boss, publish, body); c != 400 {
			t.Fatalf("沒 confirm(%q):%d", body, c)
		}
	}
	if webPublishLogs(t, o) != 0 {
		t.Fatal("被擋的請求不該記稽核")
	}
	// omx_ token:就算是組織管理員、帶 confirm 也不行(模組要求網頁登入)
	wantCode(t, o.do("POST", voiceBase+publish, `{"confirm":true}`, omx...), 403, "omx_ token 發佈")
	// 成員 403(放行時仍記稽核:稽核記的是「有人用瀏覽器試圖發佈」)
	if c := post(amy, publish, `{"confirm":true}`); c != 403 {
		t.Fatalf("成員發佈:%d", c)
	}
	// 管理員 + confirm:通過網頁層,到模組(還沒設網址 → 409)
	before := webPublishLogs(t, o)
	if c := post(boss, publish, `{"confirm":true}`); c != 409 {
		t.Fatalf("管理員發佈(沒設網址):%d", c)
	}
	if webPublishLogs(t, o) != before+1 {
		t.Fatal("放行的發佈要記一筆 web.publish")
	}
	wantPublishThrottled(t, o, boss, voiceBase+publish, 409, 1)
	// 別的限頻群組不受影響(寫設定、讀清單照常)
	wantCode(t, browser(o, boss, "GET", voiceBase+"/jobs", ""), 200, "讀取不限頻")
}

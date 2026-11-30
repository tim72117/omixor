package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"omixor-core/config"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
)

const (
	credBase    = "/api/orgs/o/integrations/credentials"
	secretKeyHx = "0101010101010101010101010101010101010101010101010101010101010101"
	// 測試用的 token:回應、稽核、狀態都不能出現整串(或中段)
	ghSecret = "ghp_SECRETtokenVALUE0123456789abcdef"
)

// looseThrottle 這個測試要做很多次寫入:放寬頻率限制(限頻本身在 TestWebUICredentialWritesThrottled 測)
func looseThrottle(t *testing.T) {
	t.Helper()
	per, total := throttlePerUser, throttleTotal
	throttlePerUser, throttleTotal = 1000, 1000
	t.Cleanup(func() { throttlePerUser, throttleTotal = per, total })
}

func withSecretKey(t *testing.T, o *oaHTTP) {
	t.Helper()
	box, err := secretbox.Keyed(config.LoadFrom(envMap(map[string]string{"OMIXOR_SECRET_KEY": secretKeyHx})))
	if err != nil {
		t.Fatal(err)
	}
	o.svc.Secrets = box
}

// seedCredential 直接在 store 放一筆憑證(測試環境對外連線被拒,走不到「驗證成功」;設定成功的路徑在 core 用假驗證測)
func seedCredential(t *testing.T, o *oaHTTP, org, kind string) {
	t.Helper()
	sealed, err := o.svc.Secrets.SealWith([]byte(ghSecret), "org:"+org+"/kind:"+kind+"/v1") // 同 core/modules/integrations 的 secretContext
	if err != nil {
		t.Fatal(err)
	}
	now := model.Now()
	if err := o.svc.Store.SaveOrgSecret(store.OrgSecret{Sealed: sealed, OrgSecretMeta: store.OrgSecretMeta{
		Org: org, Kind: kind, Method: "pat", KeyID: secretbox.SealedKeyID(sealed), Hint: "cdef", Account: "octocat", CheckedAt: &now, UpdatedAt: now}}); err != nil {
		t.Fatal(err)
	}
}

// 組織憑證的寫入(設定、刪除、重新驗證)開給瀏覽器 cookie:只有組織管理員(核心判斷),成員、別組織的成員、沒登入都不行;
// 沒有 OMIXOR_SECRET_KEY 是 503;驗證不過不存;所有回應不快取、沒有 token
func TestWebUICredentialWrites(t *testing.T) {
	skipIfMinimal(t)
	looseThrottle(t)
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")
	body := `{"method":"pat","token":"` + ghSecret + `"}`
	stored := func() int {
		l, err := o.svc.Store.ListOrgSecretMeta("o")
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}
	check := func(w *httptest.ResponseRecorder, what string) {
		t.Helper()
		noToken(t, w.Body.String(), what)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s:要 no-store", what)
		}
	}

	// 沒有金鑰:503,說明要設 OMIXOR_SECRET_KEY,不存
	w := browser(o, boss, "POST", credBase+"/github", body)
	wantCode(t, w, 503, "沒有金鑰")
	check(w, "沒有金鑰")
	if !strings.Contains(w.Body.String(), "OMIXOR_SECRET_KEY") || stored() != 0 {
		t.Fatalf("503 要說明金鑰:%s", w.Body.String())
	}

	withSecretKey(t, o)
	// 成員、別組織的成員:核心 403(不是網頁版的限制);沒登入 401
	for _, r := range [][3]string{
		{"POST", credBase + "/github", body}, {"POST", credBase + "/gitlab", `{"token":"x"}`}, {"POST", credBase + "/gcp", `{}`},
		{"POST", credBase + "/github/delete", ""}, {"POST", credBase + "/github/test", ""},
	} {
		for _, who := range []struct{ name, cookie string }{{"成員", amy}, {"別組織的成員", zed}} {
			w := browser(o, who.cookie, r[0], r[1], r[2])
			wantCode(t, w, 403, who.name+" "+r[1])
			if strings.Contains(w.Body.String(), "網頁版的登入不能做這個操作") {
				t.Fatalf("%s %s:路由要開放,拒絕要來自核心:%s", who.name, r[1], w.Body.String())
			}
			check(w, who.name+" "+r[1])
		}
		wantCode(t, o.do(r[0], r[1], r[2]), 401, "沒登入 "+r[1])
	}
	// 伺服器管理員在瀏覽器裡當一般成員:不是 o2 的組織管理員,不能動 o2 的憑證
	wantCode(t, browser(o, boss, "POST", "/api/orgs/o2/integrations/credentials/github/delete", ""), 403, "伺服器管理員動別組織")

	// 組織管理員:壞輸入的錯誤不回顯內容;驗證不過(測試環境連不到平台)不存
	for _, r := range [][3]string{
		{credBase + "/nope", body}, {credBase + "/github", "{broken " + ghSecret}, {credBase + "/github", `{"token":""}`},
		{credBase + "/github", `{"token":"` + ghSecret + `","serviceAccountJson":"x"}`},
		{credBase + "/gcp", `{"serviceAccountJson":"{\"type\":\"service_account\",\"private_key\":\"-----BEGIN PRIVATE KEY-----\"}"}`},
		{credBase + "/github", `{"token":"` + strings.Repeat("a", 40<<10) + `"}`},
	} {
		w := browser(o, boss, "POST", r[0], r[1])
		if w.Code != 400 && w.Code != 413 {
			t.Fatalf("壞輸入 %.40s:要 400 或 413,得到 %d %s", r[1], w.Code, w.Body.String())
		}
		check(w, "壞輸入")
		if strings.Contains(w.Body.String(), "aaaaaaaa") {
			t.Fatalf("不能回顯 body:%.200s", w.Body.String())
		}
	}
	w = browser(o, boss, "POST", credBase+"/github", body)
	if w.Code == 200 || w.Code == 403 || w.Code == 503 {
		t.Fatalf("驗證不過:要是核心的驗證錯誤,得到 %d %s", w.Code, w.Body.String())
	}
	check(w, "驗證不過")
	if stored() != 0 {
		t.Fatal("驗證不過不能存")
	}

	// 沒設定過:刪除、重新驗證 404
	wantCode(t, browser(o, boss, "POST", credBase+"/github/delete", ""), 404, "刪沒設定的")
	wantCode(t, browser(o, boss, "POST", credBase+"/github/test", ""), 404, "測沒設定的")

	// 已設定:成員讀得到狀態(沒有 token);重新驗證的結果寫回狀態,憑證不動;刪除後狀態回到未設定
	seedCredential(t, o, "o", "github")
	w = browser(o, amy, "GET", credBase, "")
	wantCode(t, w, 200, "成員讀狀態")
	check(w, "狀態")
	if !strings.Contains(w.Body.String(), `"account":"octocat"`) || !strings.Contains(w.Body.String(), `"hint":"cdef"`) {
		t.Fatalf("狀態:%s", w.Body.String())
	}
	w = browser(o, boss, "POST", credBase+"/github/test", "")
	check(w, "重新驗證")
	if w.Code != 200 && w.Code != 502 {
		t.Fatalf("重新驗證:%d %s", w.Code, w.Body.String())
	}
	if stored() != 1 {
		t.Fatal("重新驗證不能弄掉憑證")
	}
	w = browser(o, boss, "POST", credBase+"/github/delete", "")
	wantCode(t, w, 200, "刪除")
	check(w, "刪除")
	if stored() != 0 {
		t.Fatal("刪除後不該還在")
	}
	wantCode(t, browser(o, boss, "POST", credBase+"/github/delete", ""), 404, "重複刪除")

	// 稽核在核心:有紀錄,沒有 token
	au := o.do("GET", "/api/admin/audit", "", "Authorization", "Bearer omx_mac")
	wantCode(t, au, 200, "稽核")
	if !strings.Contains(au.Body.String(), "integration.credential.delete") {
		t.Fatalf("稽核要有刪除紀錄:%s", au.Body.String())
	}
	noToken(t, au.Body.String(), "稽核")
}

// 寫入要 CSRF 標頭與同源:缺標頭、別的來源 403(在核心 cookie 認證那一層,連路由都走不到,也不計入頻率限制)
func TestWebUICredentialWritesNeedCSRF(t *testing.T) {
	o, f := newWebUI(t)
	withSecretKey(t, o)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	seedCredential(t, o, "o", "github")
	c := tSessionCookie + "=" + boss
	for _, p := range []string{"/github", "/github/delete", "/github/test"} {
		body := `{"token":"` + ghSecret + `"}`
		wantCode(t, o.do("POST", credBase+p, body, "Cookie", c), 403, "缺 CSRF 標頭 "+p)
		wantCode(t, o.do("POST", credBase+p, body, "Cookie", c, "X-Omixor-CSRF", "1", "Origin", "https://evil.test"), 403, "別的來源 "+p)
		wantCode(t, o.do("POST", credBase+p, body, "Cookie", c, "X-Omixor-CSRF", "0"), 403, "CSRF 值不對 "+p)
	}
	if l, _ := o.svc.Store.ListOrgSecretMeta("o"); len(l) != 1 {
		t.Fatalf("被擋的請求不能動到憑證:%v", l)
	}
	// 被擋的請求不佔頻率名額:之後正常請求都還過得去
	for i := 0; i < throttlePerUser; i++ {
		if w := browser(o, boss, "POST", credBase+"/github/test", ""); w.Code == 429 {
			t.Fatalf("第 %d 次不該被限頻", i+1)
		}
	}
}

// 沒權限的人打限頻路由(核心回 403)不佔合計名額,管理員照樣能用
func TestWebUIUnauthorizedDoesNotDrainSharedThrottle(t *testing.T) {
	old := throttleTotal
	throttleTotal = 2
	t.Cleanup(func() { throttleTotal = old })
	o, f := newWebUI(t)
	withSecretKey(t, o)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	for range throttleTotal + 1 {
		wantCode(t, browser(o, amy, "POST", credBase+"/github/test", ""), 403, "沒權限")
		wantCode(t, browser(o, amy, "POST", "/api/orgs", `{"id":"nope","name":"x"}`), 403, "不能建組織")
	}
	if w := browser(o, boss, "POST", credBase+"/github/test", ""); w.Code == 429 {
		t.Fatal("合計名額被沒權限的人用掉了")
	}
	if w := browser(o, boss, "POST", "/api/orgs", `{"id":"fine","name":"x"}`); w.Code != 200 {
		t.Fatalf("建組織:%d %s", w.Code, w.Body.String())
	}
}

// 每個使用者的頻率限制:超過上限 429(固定句子),別的使用者與讀取不受影響
func TestWebUICredentialWritesThrottled(t *testing.T) {
	o, f := newWebUI(t)
	withSecretKey(t, o)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	for i := 0; i < throttlePerUser; i++ {
		if w := browser(o, boss, "POST", credBase+"/github", `{"token":"`+ghSecret+`"}`); w.Code == 429 {
			t.Fatalf("第 %d 次不該被限頻", i+1)
		}
	}
	for _, p := range []string{"/github", "/github/test", "/github/delete"} {
		w := browser(o, boss, "POST", credBase+p, `{"token":"`+ghSecret+`"}`)
		wantCode(t, w, 429, "超過上限 "+p)
		noToken(t, w.Body.String(), "429")
	}
	wantCode(t, browser(o, boss, "GET", credBase, ""), 200, "讀取不限頻")
	if w := browser(o, amy, "POST", credBase+"/github", `{"token":"x"}`); w.Code != 403 {
		t.Fatalf("別的使用者有自己的名額:%d %s", w.Code, w.Body.String())
	}
	// omx_ token(CLI)不受影響
	if w := o.do("POST", credBase+"/github", `{"token":"x"}`, "Authorization", "Bearer omx_mac"); w.Code == 429 {
		t.Fatal("omx_ token 不該被限頻")
	}
}

// 設定的 import(第一次匯入舊設定):組織管理員(核心判斷),成員、別組織的成員 403;已經存過就不動
func TestWebUISettingsImport(t *testing.T) {
	skipIfMinimal(t)
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")
	const base = "/api/orgs/o/integrations/"
	for _, r := range [][2]string{
		{"github/import", `{"repos":["acme/api"]}`}, {"gitlab/import", `{"baseUrl":"https://gitlab.example.com","projects":["g/p"]}`},
		{"gcp/import", `{"project":"proj-one","region":"asia-east1"}`},
	} {
		wantCode(t, browser(o, amy, "POST", base+r[0], r[1]), 403, "成員 "+r[0])
		wantCode(t, browser(o, zed, "POST", base+r[0], r[1]), 403, "別組織的成員 "+r[0])
		w := browser(o, boss, "POST", base+r[0], r[1])
		if strings.Contains(w.Body.String(), "網頁版的登入不能做這個操作") {
			t.Fatalf("%s:路由要開放:%s", r[0], w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s:要 no-store", r[0])
		}
		noSecrets(t, w, r[0])
	}
	w := browser(o, boss, "POST", base+"github/import", `{"repos":["other/repo"]}`)
	wantCode(t, w, 200, "再匯入一次")
	if got := jsonBody(t, w)["result"].(map[string]any)["imported"]; got != false {
		t.Fatalf("已存過不能蓋掉:%s", w.Body.String())
	}
	// 匯入沒有 CSRF 標頭:403
	wantCode(t, o.do("POST", base+"github/import", `{"repos":["a/b"]}`, "Cookie", tSessionCookie+"="+boss), 403, "匯入缺 CSRF")
}

// 憑證狀態:成員(與組織管理員)讀得到,回應不快取;沒設定時只有 kind 與 configured = false,別組織的成員 403;任何情況都沒有 token
func TestWebUICredentialStatusReadable(t *testing.T) {
	o, f := newWebUI(t)
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")
	w := browser(o, amy, "GET", "/api/orgs/o/integrations/credentials", "")
	wantCode(t, w, 200, "成員讀憑證狀態")
	if w.Header().Get("Cache-Control") != "no-store" || strings.Contains(strings.ToLower(w.Body.String()), "token") {
		t.Fatalf("要 no-store 且沒有 token:%v %s", w.Header(), w.Body.String())
	}
	wantCode(t, browser(o, zed, "GET", "/api/orgs/o/integrations/credentials", ""), 403, "別組織的成員讀憑證狀態")
}

func TestConfigureSecrets(t *testing.T) {
	key := "0202020202020202020202020202020202020202020202020202020202020202"
	var logs []string
	logf := func(f string, a ...any) { logs = append(logs, f) }
	svc := &service.Service{}
	if err := configureSecrets(svc, config.LoadFrom(envMap(nil)), logf); err != nil || svc.Secrets != nil {
		t.Fatalf("沒設金鑰:Secrets 要是 nil、不算錯:%v %v", svc.Secrets, err)
	}
	if len(logs) != 1 || logs[0] != "WARNING secrets: %s" {
		t.Fatalf("沒設金鑰要警告:%v", logs)
	}
	svc = &service.Service{}
	if err := configureSecrets(svc, config.LoadFrom(envMap(map[string]string{"OMIXOR_SECRET_KEY": key})), logf); err != nil || svc.Secrets == nil {
		t.Fatalf("%v %v", svc.Secrets, err)
	}
	if s, err := svc.Secrets.SealWith([]byte("x"), "c"); err != nil || s[:3] != "v2:" {
		t.Fatalf("%v %v", s, err)
	}
	if err := configureSecrets(&service.Service{}, config.LoadFrom(envMap(map[string]string{"OMIXOR_SECRET_KEY": "bad-SECRETVALUE"})), logf); err == nil {
		t.Fatal("壞金鑰要錯誤")
	} else if strings.Contains(err.Error(), "SECRETVALUE") {
		t.Fatalf("錯誤不能含金鑰值:%v", err)
	}
}

// 整合的唯讀路由與設定(GitHub、GitLab、GCP):瀏覽器 cookie 可以用(不是 403),回應不快取;權限照核心(沒有憑證 404/409、別組織 403)。
// 沒有登入的 cookie 不是 200。設定的 import 與憑證寫入另外在 TestWebUISettingsImport、TestWebUICredentialWrites 測。
func TestWebUIIntegrationRoutesOpenToBrowser(t *testing.T) {
	skipIfMinimal(t)
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")
	const base = "/api/orgs/o/integrations/"
	reads := []string{
		"github", "github/overview", "github/runs?repo=a/b", "github/runs/7/jobs?repo=a/b", "github/jobs/9/log?repo=a/b", "github/pull?repo=a/b&number=1",
		"gitlab", "gitlab/overview", "gitlab/pipelines/5/jobs?project=a/b", "gitlab/jobs/9/log?project=a/b", "gitlab/mr?project=a/b&iid=1",
		"gcp/settings", "gcp/overview", "gcp/revisions?service=api", "gcp/executions?job=j", "gcp/logs?service=api", "gcp/metrics?service=api",
	}
	for _, who := range []struct{ name, cookie string }{{"組織管理員", boss}, {"成員", amy}} {
		for _, r := range reads {
			w := browser(o, who.cookie, "GET", base+r, "")
			if w.Code == 403 && strings.Contains(w.Body.String(), "網頁版的登入不能做這個操作") {
				t.Fatalf("%s GET %s:瀏覽器要能用:%d %s", who.name, r, w.Code, w.Body.String())
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s GET %s:要 no-store", who.name, r)
			}
			noSecrets(t, w, r)
		}
	}
	// 別組織的成員:核心拒絕(不是網頁版的限制)
	for _, r := range []string{"github", "gitlab", "gcp/settings", "github/overview", "gcp/overview"} {
		wantCode(t, browser(o, zed, "GET", base+r, ""), 403, "別組織的成員 "+r)
	}
	// 沒設定憑證的概況:成員看到的是核心的固定句子(沒有金鑰 503,有金鑰沒憑證 404),不是 200
	if c := browser(o, amy, "GET", base+"github/overview", "").Code; c != 404 && c != 503 {
		t.Fatalf("GitHub 沒憑證:要 404 或 503,得到 %d", c)
	}
	// 設定可以讀
	wantCode(t, browser(o, amy, "GET", base+"github", ""), 200, "成員讀 GitHub 設定")
	wantCode(t, browser(o, amy, "GET", base+"gitlab", ""), 200, "成員讀 GitLab 設定")
	wantCode(t, browser(o, amy, "GET", base+"gcp/settings", ""), 200, "成員讀 GCP 設定")
	// 沒有登入
	wantCode(t, o.do("GET", base+"github", ""), 401, "沒登入")
}

// 組織設定的寫入(GitHub repo、GitLab 網址與專案、GCP 專案):只有組織管理員(核心判斷),成員與別組織的成員 403;寫入後讀得到
func TestWebUIIntegrationSettingsAdminOnly(t *testing.T) {
	skipIfMinimal(t)
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")
	const base = "/api/orgs/o/integrations/"
	for _, r := range [][3]string{
		{"POST", base + "github", `{"add":["acme/api"]}`},
		{"POST", base + "gitlab", `{"baseUrl":"https://gitlab.example.com","add":["g/p"]}`},
	} {
		wantCode(t, browser(o, amy, r[0], r[1], r[2]), 403, "成員 "+r[1])
		wantCode(t, browser(o, zed, r[0], r[1], r[2]), 403, "別組織的成員 "+r[1])
		w := browser(o, boss, r[0], r[1], r[2])
		wantCode(t, w, 200, "組織管理員 "+r[1])
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s:要 no-store", r[1])
		}
		noSecrets(t, w, r[1])
	}
	// GCP:成員被核心的管理員檢查擋下;組織管理員過了這關,測試環境沒有伺服器允許的專案(ADC),所以被專案允許清單擋下(也是核心,不是網頁版的限制)
	gcp := `{"project":"proj-one","region":"asia-east1"}`
	if w := browser(o, amy, "POST", base+"gcp/settings", gcp); w.Code != 403 || strings.Contains(w.Body.String(), "OMIXOR_GCP_PROJECTS") {
		t.Fatalf("成員改 GCP 設定:%d %s", w.Code, w.Body.String())
	}
	if w := browser(o, boss, "POST", base+"gcp/settings", gcp); w.Code != 403 || !strings.Contains(w.Body.String(), "OMIXOR_GCP_PROJECTS") {
		t.Fatalf("組織管理員改 GCP 設定要走到核心的專案檢查:%d %s", w.Code, w.Body.String())
	}
	for path, want := range map[string]string{"github": "acme/api", "gitlab": "gitlab.example.com"} {
		w := browser(o, amy, "GET", base+path, "")
		wantCode(t, w, 200, "成員讀 "+path)
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s 要有 %s:%s", path, want, w.Body.String())
		}
	}
	// 設定壞格式:核心的 400 照回
	wantCode(t, browser(o, boss, "POST", base+"github", `{"add":["not a repo"]}`), 400, "壞的 repo")
}

// 啟動時整合模組的維運設定有誤(OMIXOR_GCP_PROJECTS 格式不對等)要回錯誤,讓伺服器拒絕啟動;訊息是中文、指出環境變數
func TestConfigureModulesRejectsMalformed(t *testing.T) {
	skipIfMinimal(t)
	for env, v := range map[string]string{"OMIXOR_GCP_PROJECTS": "acme", "OMIXOR_INTEGRATION_ALLOWED_HOSTS": "https://git.corp.test", "OMIXOR_GITLAB_CA_FILE": "/nonexistent/ca.pem"} {
		err := module.ConfigureAll(config.LoadFrom(envMap(map[string]string{env: v})))
		if err == nil || !strings.Contains(err.Error(), env) || !strings.Contains(err.Error(), "integrations") {
			t.Errorf("%s 不對要拒絕啟動:%v", env, err)
		}
	}
}

package visitors_test

import (
	"strings"
	"testing"
	"time"
)

// ---- 憑證 ----

func TestCredentialVerify(t *testing.T) {
	e, boss, alice := newEnv(t, true)

	// 還沒設網址:不能存憑證(409),也不會連網站
	code, out := e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(409, code, out, "沒設網址")
	if e.site.hitCount() != 0 {
		t.Fatal("沒設網址不該連網站")
	}
	e.as(boss, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`"}`)

	// 成員不能存;壞 token 被網站拒絕(401)不存;對的 token 存起來,帳號是網站主機
	code, out = e.as(alice, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(403, code, out, "成員存憑證")
	code, out = e.as(boss, "POST", credPath, `{"token":"adm_wrongTokenValue0123456789"}`)
	e.want(400, code, out, "壞 token", "wrongTokenValue")
	if _, err := e.st.GetOrgSecret("o1", "visitors"); err == nil {
		t.Fatal("驗證失敗不該存")
	}
	code, out = e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(200, code, out, "存憑證")
	if !strings.Contains(out, `"configured":true`) || !strings.Contains(out, siteHost) || !strings.Contains(out, `"method":"bearer"`) {
		t.Fatalf("狀態:%s", out)
	}
	// 驗證只打最小範圍,而且帶 Bearer
	if q := e.site.lastQuery(); q != "/api/admin/overview?range=30m" {
		t.Fatalf("驗證要讀最小範圍:%s", q)
	}
	// 成員讀得到狀態(有 visitors 這一種),沒有任何讀回 token 的路徑
	code, out = e.as(alice, "GET", "/api/orgs/o1/integrations/credentials", "")
	e.want(200, code, out, "成員讀憑證狀態")
	if !strings.Contains(out, `"kind":"visitors"`) {
		t.Fatalf("憑證列表要有 visitors:%s", out)
	}
	// 其他方法(method)不收
	code, out = e.as(boss, "POST", credPath, `{"method":"pat","token":"`+siteToken+`"}`)
	e.want(400, code, out, "不認得的 method")
}

func TestCredentialVerifyUpstreamErrors(t *testing.T) {
	e, boss, _ := newEnv(t, true)
	e.as(boss, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`"}`)
	for _, c := range []struct {
		status int
		want   int
	}{{403, 400}, {500, 502}, {404, 404}} {
		e.site.set(c.status, nil, `{"error":"detail SECRETDETAIL"}`)
		code, out := e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
		e.want(c.want, code, out, "上游回應", "SECRETDETAIL")
	}
	// 回應不是統計物件:不存
	e.site.set(200, nil, `[1,2]`)
	code, out := e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(502, code, out, "格式不對")
}

func TestCredentialNeedsSecretKey(t *testing.T) {
	e, boss, _ := newEnv(t, false)
	e.as(boss, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`"}`)
	code, out := e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(503, code, out, "沒有加密金鑰")
}

// ---- 設定 ----

func TestSettingsAuthz(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	carol := e.login("evo-carol")

	// 沒存過:成員可讀,空白預設
	code, out := e.as(alice, "GET", o1+"settings", "")
	e.want(200, code, out, "成員讀")
	if r := result(t, out); r["baseUrl"] != "" || r["saved"] != false {
		t.Fatalf("預設:%s", out)
	}
	// 成員不能改;非成員 403;沒登入 401;角色與 OAuth 不行
	code, out = e.as(alice, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`"}`)
	e.want(403, code, out, "成員改")
	code, out = e.as(carol, "GET", o1+"settings", "")
	e.want(403, code, out, "非成員讀")
	code, out = e.as(carol, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`"}`)
	e.want(403, code, out, "非成員改")
	code, out = e.call("", "GET", o1+"settings", "")
	e.want(401, code, out, "沒登入")
	if code, _ := e.call("omxo_0123456789abcdef", "GET", o1+"settings", ""); code != 401 && code != 403 {
		t.Fatalf("OAuth 讀設定要被擋:%d", code)
	}

	// 管理員改:網址正規化(網址大小寫、結尾斜線)、署名、成員讀得到
	code, out = e.as(boss, "POST", o1+"settings", `{"baseUrl":" https://Site.Example.com/ ","name":"  Evoleap  "}`)
	e.want(200, code, out, "管理員改")
	r := result(t, out)
	if r["baseUrl"] != siteBase || r["name"] != "Evoleap" || r["saved"] != true || r["updatedBy"] == "" {
		t.Fatalf("存好的設定:%s", out)
	}
	code, out = e.as(alice, "GET", o1+"settings", "")
	e.want(200, code, out, "成員讀")
	if r := result(t, out); r["baseUrl"] != siteBase {
		t.Fatalf("%s", out)
	}
	// 沒給的欄位不動、空字串清掉
	e.as(boss, "POST", o1+"settings", `{"name":"B"}`)
	_, out = e.as(alice, "GET", o1+"settings", "")
	if r := result(t, out); r["baseUrl"] != siteBase || r["name"] != "B" {
		t.Fatalf("只改 name:%s", out)
	}
	e.as(boss, "POST", o1+"settings", `{"baseUrl":""}`)
	_, out = e.as(alice, "GET", o1+"settings", "")
	if r := result(t, out); r["baseUrl"] != "" {
		t.Fatalf("清掉:%s", out)
	}
}

func TestSettingsRejectBadURL(t *testing.T) {
	e, boss, _ := newEnv(t, true)
	for _, bad := range []string{"http://site.example.com", "ftp://site.example.com", "site.example.com", "https://", "https://u:p@site.example.com",
		"https://site.example.com/?x=1", "https://site.example.com/#a", "javascript:alert(1)", strings.Repeat("https://a.example.com/", 20)} {
		code, out := e.as(boss, "POST", o1+"settings", `{"baseUrl":"`+bad+`"}`)
		e.want(400, code, out, "壞網址 "+bad)
	}
	code, out := e.as(boss, "POST", o1+"settings", `{"name":"`+strings.Repeat("字", 61)+`"}`)
	e.want(400, code, out, "名稱太長")
	code, out = e.as(boss, "POST", o1+"settings", `not json`)
	e.want(400, code, out, "格式不對")
	// 帶路徑的 https 網址可以(網站可能掛在子路徑)
	code, out = e.as(boss, "POST", o1+"settings", `{"baseUrl":"https://site.example.com:8443/app/"}`)
	e.want(200, code, out, "子路徑與連接埠")
	if r := result(t, out); r["baseUrl"] != "https://site.example.com:8443/app" {
		t.Fatalf("%s", out)
	}
}

// ---- 統計 ----

func TestOverviewParseAndRanges(t *testing.T) {
	e, boss, alice := newEnv(t, true)

	// 沒設網址、沒憑證:409(不是 500,不連網站)
	code, out := e.as(alice, "GET", o1+"overview", "")
	e.want(409, code, out, "沒設網址")
	e.as(boss, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`"}`)
	code, out = e.as(alice, "GET", o1+"overview", "")
	e.want(409, code, out, "沒憑證")
	if e.site.hitCount() != 0 {
		t.Fatal("沒設好不該連網站")
	}
	e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)

	// 預設範圍 1d;解析、漏斗、登入門檻、有播放器的課;null 都是 []
	n := e.site.hitCount()
	code, out = e.as(alice, "GET", o1+"overview", "")
	e.want(200, code, out, "成員讀")
	if q := e.site.queries[n]; q != "/api/admin/overview?range=1d" {
		t.Fatalf("預設範圍:%s", q)
	}
	if e.site.auths[n] != "Bearer "+siteToken {
		t.Fatal("要帶管理員 token")
	}
	r := result(t, out)
	f := r["funnel"].(map[string]any)
	if r["range"] != "1d" || r["users"] != 12.0 || r["activeUsers"] != 5.0 || r["guests"] != 340.0 ||
		f["tracked"] != 110.0 || f["ready"] != 101.0 || f["played"] != 42.0 || f["failed"] != 3.0 || f["bots"] != 7.0 {
		t.Fatalf("統計:%s", out)
	}
	if g := r["gates"].([]any); len(g) != 1 || g[0].(map[string]any)["name"] != "/courses/tools/0" || g[0].(map[string]any)["count"] != 5.0 {
		t.Fatalf("登入門檻:%v", r["gates"])
	}
	var lessons []string
	for _, l := range r["playerLessons"].([]any) {
		lessons = append(lessons, l.(map[string]any)["lesson"].(string))
	}
	if strings.Join(lessons, ",") != "l0/0.0,l0/0.1" {
		t.Fatalf("有播放器的課:%v", lessons)
	}
	if strings.Contains(out, "null") {
		t.Fatalf("null 要變成 []:%s", out)
	}
	if !strings.Contains(out, `"openedAt":"2026-11-10T08:00:00Z"`) || r["stale"] != false || r["rateLimited"] != false || r["fetchedAt"] == nil {
		t.Fatalf("時間與新舊欄位:%s", out)
	}

	// 範圍白名單:all 不帶 range;其他值 400,不連網站
	for _, rng := range []string{"all", "30m", "12h", "7d"} {
		before := e.site.hitCount()
		code, out = e.as(alice, "GET", o1+"overview?range="+rng, "")
		e.want(200, code, out, "範圍 "+rng)
		want := "/api/admin/overview?range=" + rng
		if rng == "all" {
			want = "/api/admin/overview"
		}
		if got := e.site.queries[before]; got != want || result(t, out)["range"] != rng {
			t.Fatalf("範圍 %s 送給網站的是 %s", rng, got)
		}
	}
	before := e.site.hitCount()
	for _, bad := range []string{"2y", "1d%3Bx", "../x", "ALL", "1D"} {
		code, out = e.as(alice, "GET", o1+"overview?range="+bad, "")
		e.want(400, code, out, "壞範圍 "+bad)
	}
	if e.site.hitCount() != before {
		t.Fatal("範圍不合格不該連網站")
	}
	// 網站只被問過設定的那台主機
	if !e.site.contacted(siteHost) || len(e.site.hosts) != e.site.hitCount() {
		t.Fatal("只該連設定的網站")
	}
}

func TestOverviewDenied(t *testing.T) {
	e, boss, _ := newEnv(t, true)
	e.setup(boss)
	carol := e.login("evo-carol")
	code, out := e.as(carol, "GET", o1+"overview", "")
	e.want(403, code, out, "非成員")
	if code, _ = e.call("", "GET", o1+"overview", ""); code != 401 {
		t.Fatalf("沒登入:%d", code)
	}
	if code, _ = e.call("omxo_0123456789abcdef", "GET", o1+"overview", ""); code != 401 && code != 403 {
		t.Fatalf("OAuth 或亂填的 token:%d", code)
	}
}

func TestOverviewCacheAndRefreshThrottle(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	e.setup(boss)
	base := e.site.hitCount() // 存憑證時驗證打過一次

	get := func(q string) map[string]any {
		code, out := e.as(alice, "GET", o1+"overview"+q, "")
		e.want(200, code, out, "讀 "+q)
		return result(t, out)
	}
	get("")
	get("")
	get("?range=1d")
	if n := e.site.hitCount() - base; n != 1 {
		t.Fatalf("60 秒內同範圍只打一次網站:%d", n)
	}
	get("?range=7d") // 不同範圍是另一份快取
	if n := e.site.hitCount() - base; n != 2 {
		t.Fatalf("換範圍要再讀:%d", n)
	}

	// 重新整理:資料還太新(不到 10 秒)→ 直接給快取
	get("?refresh=1")
	if n := e.site.hitCount() - base; n != 2 {
		t.Fatalf("10 秒內重新整理不該再打網站:%d", n)
	}
	// 過了 10 秒:放行一次,隨後又在節流間隔內
	e.advance(11 * time.Second)
	get("?refresh=1")
	if n := e.site.hitCount() - base; n != 3 {
		t.Fatalf("過了 10 秒的重新整理要放行:%d", n)
	}
	get("?refresh=1")
	if n := e.site.hitCount() - base; n != 3 {
		t.Fatalf("剛放行過,再按要被節流:%d", n)
	}
	// 節流是每個組織:另一個範圍(資料也已超過 10 秒)的重新整理同樣被擋
	get("?range=7d&refresh=1")
	if n := e.site.hitCount() - base; n != 3 {
		t.Fatalf("同組織的重新整理共用節流:%d", n)
	}
	// 過了 TTL 一律重讀
	e.advance(61 * time.Second)
	if r := get(""); r["stale"] != false {
		t.Fatal("重讀成功不是舊資料")
	}
	if n := e.site.hitCount() - base; n != 4 {
		t.Fatalf("超過 60 秒要重讀:%d", n)
	}
}

func TestOverviewStaleOnUpstreamError(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	e.setup(boss)
	get := func() (int, string) { return e.as(alice, "GET", o1+"overview", "") }

	// 沒有舊資料:上游錯誤直接回錯誤,不含上游內容
	e.site.set(500, nil, `{"error":"boom SECRETDETAIL"}`)
	code, out := get()
	e.want(502, code, out, "沒有舊資料", "SECRETDETAIL")
	e.site.set(0, nil, "")
	code, out = get()
	e.want(200, code, out, "恢復")

	// 有舊資料:上游出錯(500、401)回舊的並標 stale、附原因
	e.advance(61 * time.Second)
	for _, st := range []int{500, 401} {
		e.site.set(st, nil, `{"error":"x SECRETDETAIL"}`)
		code, out = get()
		e.want(200, code, out, "上游出錯", "SECRETDETAIL")
		r := result(t, out)
		if r["stale"] != true || r["rateLimited"] != false || r["users"] != 12.0 || r["staleReason"] == "" || r["staleReason"] == nil {
			t.Fatalf("出錯要回舊資料:%s", out)
		}
	}
	// 限流:回舊資料並標 rateLimited,退避期間不再打網站;過了 Retry-After 才再試
	e.site.set(429, map[string]string{"Retry-After": "120"}, `{"error":"slow down"}`)
	code, out = get()
	e.want(200, code, out, "限流")
	if r := result(t, out); r["stale"] != true || r["rateLimited"] != true {
		t.Fatalf("限流:%s", out)
	}
	n := e.site.hitCount()
	e.site.set(0, nil, "")
	e.advance(61 * time.Second)
	code, out = get()
	e.want(200, code, out, "退避中")
	if r := result(t, out); r["rateLimited"] != true || e.site.hitCount() != n {
		t.Fatalf("退避中不該打網站:%s hits %d→%d", out, n, e.site.hitCount())
	}
	e.advance(61 * time.Second) // 總共超過 120 秒
	code, out = get()
	e.want(200, code, out, "退避結束")
	if r := result(t, out); r["stale"] != false || r["rateLimited"] != false || e.site.hitCount() != n+1 {
		t.Fatalf("退避結束要重讀:%s", out)
	}
}

func TestOverviewRateLimitedWithoutCache(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	e.setup(boss)
	e.site.set(429, nil, "")
	code, out := e.as(alice, "GET", o1+"overview", "")
	e.want(429, code, out, "限流且沒有舊資料")
	n := e.site.hitCount()
	code, out = e.as(alice, "GET", o1+"overview", "")
	e.want(429, code, out, "退避中")
	if e.site.hitCount() != n {
		t.Fatal("退避中不該打網站")
	}
}

func TestOverviewBadUpstreamFormat(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	e.setup(boss)
	for _, body := range []string{`[1]`, `"x"`, `not json`} {
		e.advance(61 * time.Second)
		e.site.set(200, nil, body)
		code, out := e.as(alice, "GET", o1+"overview", "")
		e.want(502, code, out, "格式不對 "+body)
	}
	// 缺欄位、型別不符都用預設值
	e.advance(61 * time.Second)
	e.site.set(200, nil, `{"users":1,"guests":"很多","guestStats":{"homeVisits":2.5,"devices":["壞的"]},"extra":true}`)
	code, out := e.as(alice, "GET", o1+"overview", "")
	e.want(200, code, out, "寬鬆解碼")
	if r := result(t, out); r["users"] != 1.0 || r["guests"] != 0.0 {
		t.Fatalf("%s", out)
	}
}

// 換網址、換憑證:快取不會被舊的共用(key 含網址與憑證指紋;換網址另外立刻作廢)
func TestCacheInvalidatedBySettingsAndCredential(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	e.setup(boss)
	e.as(alice, "GET", o1+"overview", "")
	n := e.site.hitCount()
	e.as(alice, "GET", o1+"overview", "")
	if e.site.hitCount() != n {
		t.Fatal("快取沒生效")
	}
	// 改名稱也走設定存檔:快取作廢,下一次重讀
	e.as(boss, "POST", o1+"settings", `{"name":"X"}`)
	e.as(alice, "GET", o1+"overview", "")
	if e.site.hitCount() != n+1 {
		t.Fatalf("設定改了要重讀:%d→%d", n, e.site.hitCount())
	}
	// 移除憑證:不能再讀(不會拿快取給沒有憑證的組織)
	code, out := e.as(boss, "POST", credPath+"/delete", "")
	e.want(200, code, out, "移除憑證")
	code, out = e.as(alice, "GET", o1+"overview", "")
	e.want(409, code, out, "沒憑證不給快取")
}

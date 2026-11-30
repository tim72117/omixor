package facebook_test

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"omixor-core/client"
)

func getOK(t *testing.T, e *env, c *client.Client, path string) map[string]any {
	t.Helper()
	code, out := e.as(c, "GET", o1+path, "")
	e.want(200, code, out, path)
	return result(t, out)
}

func TestReadAuthzAndNotConfigured(t *testing.T) {
	e, boss, alice := newEnv(t)
	carol := e.login("evo-carol")
	// 還沒設憑證:成員讀得到設定,其他讀取是 409
	for _, p := range []string{"pages", "posts", "insights", "scheduled"} {
		code, out := e.as(alice, "GET", o1+p, "")
		e.want(409, code, out, "沒憑證 "+p)
		if !strings.Contains(out, "not connected") {
			t.Fatalf("%s:%s", p, out)
		}
	}
	e.setup(boss)
	for _, p := range []string{"pages", "posts", "insights", "scheduled", "drafts", "settings"} {
		code, out := e.as(carol, "GET", o1+p, "")
		e.want(403, code, out, "非成員 "+p)
		code, out = e.call("", "GET", o1+p, "")
		e.want(401, code, out, "沒登入 "+p)
	}
	if code, _ := e.as(boss, "GET", "/api/orgs/o2/integrations/facebook/pages", ""); code != 409 {
		t.Fatalf("別的組織沒憑證:%d", code)
	}
}

func TestPagesCacheRefreshStale(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	base := e.fg.hits()
	r := getOK(t, e, alice, "pages")
	pages := list(t, r["pages"])
	if len(pages) != 2 || r["connected"] != true || r["apiVersion"] != "v24.0" || r["stale"] != false {
		t.Fatalf("%v", r)
	}
	p0 := pages[0].(map[string]any)
	if p0["id"] != pageA || p0["name"] != "Page 111" || p0["fanCount"] != 120.0 || p0["followersCount"] != 150.0 || p0["picture"] != "https://img.example/p.png" {
		t.Fatalf("%v", p0)
	}
	if n := e.fg.hits() - base; n != 2 {
		t.Fatalf("第一次讀:每個專頁一個請求,實際 %d", n)
	}
	for _, req := range e.fg.all()[base:] {
		if req.Query.Get("fields") == "" || req.Query.Get("access_token") != "" {
			t.Fatalf("請求:%+v", req)
		}
	}
	getOK(t, e, alice, "pages")
	if e.fg.hits()-base != 2 {
		t.Fatal("60 秒內共用快取")
	}

	// 手動重新整理:資料不到 10 秒不重讀;之後放行;同一個組織的另一份資料緊接著重新整理被節流
	getOK(t, e, alice, "pages?refresh=1")
	if e.fg.hits()-base != 2 {
		t.Fatal("太新的資料不重讀")
	}
	e.advance(11 * time.Second)
	getOK(t, e, alice, "pages?refresh=1")
	if e.fg.hits()-base != 4 {
		t.Fatalf("過 10 秒的重新整理要重讀:%d", e.fg.hits()-base)
	}
	getOK(t, e, alice, "posts?page="+pageA+"&insights=0") // 新資料(第一次讀)
	n := e.fg.hits()
	e.advance(11 * time.Second)
	getOK(t, e, alice, "posts?page="+pageA+"&insights=0&refresh=1") // 放行一次
	if e.fg.hits() != n+1 {
		t.Fatalf("重新整理放行:%d", e.fg.hits()-n)
	}
	getOK(t, e, alice, "pages?refresh=1") // 年紀 22 秒,但組織的重新整理剛放行過 → 節流,不重讀
	if e.fg.hits() != n+1 {
		t.Fatal("同一個組織 10 秒內只放行一次重新整理")
	}

	// TTL 過了:重讀
	e.advance(61 * time.Second)
	base = e.fg.hits()
	getOK(t, e, alice, "pages")
	if e.fg.hits()-base != 2 {
		t.Fatalf("TTL 過了要重讀:%d", e.fg.hits()-base)
	}

	// 上游出錯:回舊資料並標 stale 與原因,不含上游內容與權杖
	e.advance(61 * time.Second)
	e.fg.set(500, nil, `{"error":{"message":"boom `+tokA+`","code":2}}`)
	r = getOK(t, e, alice, "pages")
	if r["stale"] != true || r["rateLimited"] != false || !strings.Contains(r["staleReason"].(string), "Facebook") || len(list(t, r["pages"])) != 2 {
		t.Fatalf("%v", r)
	}
	// 恢復:下一次就是新的
	e.fg.set(0, nil, "")
	if r = getOK(t, e, alice, "pages"); r["stale"] != false {
		t.Fatalf("%v", r)
	}
}

func TestRateLimitBackoff(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	getOK(t, e, alice, "pages")
	e.advance(61 * time.Second)
	e.fg.set(429, map[string]string{"Retry-After": "120"}, `{"error":{"message":"slow down","code":4}}`)
	r := getOK(t, e, alice, "pages")
	if r["stale"] != true || r["rateLimited"] != true {
		t.Fatalf("限流回舊資料:%v", r)
	}
	n := e.fg.hits()
	r = getOK(t, e, alice, "pages")
	if r["rateLimited"] != true || e.fg.hits() != n {
		t.Fatalf("退避中不打上游:%v %d", r, e.fg.hits()-n)
	}
	e.fg.set(0, nil, "")
	e.advance(10 * time.Minute)
	if r = getOK(t, e, alice, "pages"); r["stale"] != false || r["rateLimited"] != false {
		t.Fatalf("退避結束:%v", r)
	}

	// Graph 用 HTTP 400 + code 4 表示限流(不是 429)也算;沒有舊資料時回 429
	e2, boss2, alice2 := newEnv(t)
	e2.setup(boss2)
	e2.fg.set(400, nil, `{"error":{"message":"Application request limit reached","code":4}}`)
	code, out := e2.as(alice2, "GET", o1+"insights?page="+pageA, "")
	e2.want(429, code, out, "沒舊資料的限流")
}

func TestPostsRoute(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	base := e.fg.hits()
	r := getOK(t, e, alice, "posts?page="+pageA+"&limit=5&insights=0")
	pp := list(t, r["pages"])
	if len(pp) != 1 {
		t.Fatalf("%v", r)
	}
	pg := pp[0].(map[string]any)
	posts := list(t, pg["posts"])
	p0 := posts[0].(map[string]any)
	if pg["pageId"] != pageA || len(posts) != 2 || p0["reactions"] != 7.0 || p0["comments"] != 2.0 || p0["shares"] != 1.0 || p0["engagement"] != 10.0 ||
		p0["createdTime"] != "2026-11-10T08:00:00Z" || p0["permalink"] != "https://fb.example/1" || p0["isPublished"] != true {
		t.Fatalf("%v", pg)
	}
	if posts[1].(map[string]any)["engagement"] != nil {
		t.Fatal("沒有互動欄位時 engagement 是 null")
	}
	reqs := e.fg.all()[base:]
	if len(reqs) != 1 || !strings.HasSuffix(reqs[0].Path, "/"+pageA+"/posts") || reqs[0].Query.Get("limit") != "5" || !strings.Contains(reqs[0].Query.Get("fields"), "reactions.summary") {
		t.Fatalf("送給 Graph 的:%+v", reqs)
	}
	// limit 夾在 1–50
	getOK(t, e, alice, "posts?page="+pageA+"&limit=999&insights=0")
	if q := e.fg.all()[e.fg.hits()-1].Query.Get("limit"); q != "50" {
		t.Fatalf("limit 夾到 50:%s", q)
	}
	// 含成效(預設):每篇貼文一次成效請求,period=lifetime
	base = e.fg.hits()
	r = getOK(t, e, alice, "posts?page="+pageA)
	post := list(t, list(t, r["pages"])[0].(map[string]any)["posts"])[0].(map[string]any)
	ms := list(t, post["insights"])
	if len(ms) != 3 {
		t.Fatalf("%v", post["insights"])
	}
	reach, reactions := ms[0].(map[string]any), ms[2].(map[string]any)
	if reach["key"] != "reach" || reach["status"] != "ok" || reach["label"] != "Reach" || reactions["total"] != 7.0 || reactions["breakdown"].(map[string]any)["like"] != 5.0 {
		t.Fatalf("%v", ms)
	}
	if n := e.fg.hits() - base; n != 3 {
		t.Fatalf("貼文 + 2 篇成效 = 3 個請求,實際 %d", n)
	}
	for _, req := range e.fg.all()[base+1:] {
		if req.Query.Get("period") != "lifetime" || !strings.HasSuffix(req.Path, "/insights") {
			t.Fatalf("成效請求:%+v", req)
		}
	}
	// 不指定專頁:兩個專頁;用名稱找(不分大小寫)
	if n := len(list(t, getOK(t, e, alice, "posts?insights=0")["pages"])); n != 2 {
		t.Fatalf("全部專頁:%d", n)
	}
	r = getOK(t, e, alice, "posts?insights=0&page="+url.QueryEscape("page 222"))
	if list(t, r["pages"])[0].(map[string]any)["pageId"] != pageB {
		t.Fatalf("用名稱找:%v", r)
	}
	code, out := e.as(alice, "GET", o1+"posts?page=nope", "")
	e.want(404, code, out, "找不到專頁")
	if !strings.Contains(out, "Available") || !strings.Contains(out, pageA) {
		t.Fatalf("要列出可用的專頁:%s", out)
	}
}

func TestPostsPartialAndSingleFailure(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	e.fg.bad[pageB] = true
	r := getOK(t, e, alice, "posts?insights=0")
	pp := list(t, r["pages"])
	a, b := pp[0].(map[string]any), pp[1].(map[string]any)
	if a["error"] != nil || len(list(t, a["posts"])) != 2 || !strings.Contains(b["error"].(string), "rejected the Page token") || len(list(t, b["posts"])) != 0 {
		t.Fatalf("多個專頁:壞的帶 error,好的照常:%v", pp)
	}
	// 只讀壞的那一個:整個回錯誤(畫面能顯示原因),而且不是 401
	code, out := e.as(alice, "GET", o1+"posts?insights=0&page="+pageB, "")
	e.want(502, code, out, "單一專頁失敗")
}

func TestInsightsRoute(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	code, out := e.as(alice, "GET", o1+"insights?period=hour", "")
	e.want(400, code, out, "period 白名單")
	if e.fg.hits() != 2 {
		t.Fatalf("壞的 period 不該連 Graph(憑證驗證 2 次):%d", e.fg.hits())
	}
	getOK(t, e, alice, "pages") // 讓 fanCount 進快取
	base := e.fg.hits()
	r := getOK(t, e, alice, "insights?page="+pageA)
	pg := list(t, r["pages"])[0].(map[string]any)
	ms := list(t, pg["metrics"])
	by := map[string]map[string]any{}
	for _, m := range ms {
		by[m.(map[string]any)["key"].(string)] = m.(map[string]any)
	}
	if pg["period"] != "day" || len(ms) != 5 || by["reach"]["total"] != 25.0 || by["followers"]["total"] != 110.0 || by["reach"]["metric"] != "page_impressions_unique" ||
		pg["fanCount"] != 120.0 || pg["since"] == nil || pg["until"] == nil || len(list(t, by["reach"]["values"])) != 2 {
		t.Fatalf("%v", pg)
	}
	req := e.fg.all()[base]
	if req.Query.Get("period") != "day" || !strings.Contains(req.Query.Get("metric"), "page_impressions_unique,page_total_media_view_unique") {
		t.Fatalf("成效請求:%+v", req)
	}
	since, _ := strconv.ParseInt(req.Query.Get("since"), 10, 64)
	until, _ := strconv.ParseInt(req.Query.Get("until"), 10, 64)
	if d := until - since; d != 28*86400 {
		t.Fatalf("預設 28 天:%d", d)
	}
	// 成效快取 5 分鐘
	e.advance(4 * time.Minute)
	getOK(t, e, alice, "insights?page="+pageA)
	if e.fg.hits() != base+1 {
		t.Fatal("5 分鐘內共用")
	}
	e.advance(2 * time.Minute)
	getOK(t, e, alice, "insights?page="+pageA)
	if e.fg.hits() != base+2 {
		t.Fatal("5 分鐘後重讀")
	}
	// week:合計用最後一筆(不加總);days 夾到 90
	r = getOK(t, e, alice, "insights?page="+pageA+"&period=week&days=999")
	by = map[string]map[string]any{}
	for _, m := range list(t, list(t, r["pages"])[0].(map[string]any)["metrics"]) {
		by[m.(map[string]any)["key"].(string)] = m.(map[string]any)
	}
	if by["reach"]["total"] != 15.0 {
		t.Fatalf("week 用最後一筆:%v", by["reach"])
	}
	last := e.fg.all()[e.fg.hits()-1]
	s2, _ := strconv.ParseInt(last.Query.Get("since"), 10, 64)
	u2, _ := strconv.ParseInt(last.Query.Get("until"), 10, 64)
	if last.Query.Get("period") != "week" || u2-s2 != 90*86400 {
		t.Fatalf("days 夾到 90:%+v", last.Query)
	}
}

func TestInsightsDeprecatedMetrics(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	// reach 的第一個候選被淘汰:改用第二個
	e.fg.dead["page_impressions_unique"] = true
	r := getOK(t, e, alice, "insights?page="+pageA)
	m := metricOf(t, r, "reach")
	if m["status"] != "ok" || m["metric"] != "page_total_media_view_unique" {
		t.Fatalf("%v", m)
	}
	// 兩個候選都被淘汰:deprecated,total 是 null,其他指標不受影響
	e.fg.dead["page_total_media_view_unique"] = true
	e.advance(6 * time.Minute)
	r = getOK(t, e, alice, "insights?page="+pageA)
	m = metricOf(t, r, "reach")
	if m["status"] != "deprecated" || m["total"] != nil || m["note"] == nil || metricOf(t, r, "followers")["status"] != "ok" {
		t.Fatalf("%v", m)
	}
	// 被淘汰的指標之後不再問
	e.advance(6 * time.Minute)
	n := e.fg.hits()
	getOK(t, e, alice, "insights?page="+pageA)
	for _, req := range e.fg.all()[n:] {
		if strings.Contains(req.Query.Get("metric"), "page_impressions_unique") || strings.Contains(req.Query.Get("metric"), "page_total_media_view_unique") {
			t.Fatalf("不該再問被淘汰的指標:%s", req.Query.Get("metric"))
		}
	}
}

func metricOf(t *testing.T, r map[string]any, key string) map[string]any {
	t.Helper()
	for _, m := range list(t, list(t, r["pages"])[0].(map[string]any)["metrics"]) {
		if m.(map[string]any)["key"] == key {
			return m.(map[string]any)
		}
	}
	t.Fatalf("沒有指標 %s", key)
	return nil
}

func TestScheduledRoute(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	r := getOK(t, e, alice, "scheduled?page="+pageA)
	pg := list(t, r["pages"])[0].(map[string]any)
	sc := list(t, pg["scheduled"])
	if len(sc) != 2 || sc[0].(map[string]any)["message"] != "sooner" || sc[0].(map[string]any)["isPublished"] != false || sc[0].(map[string]any)["scheduledTime"] == nil {
		t.Fatalf("排程時間早的在前:%v", sc)
	}
	if !strings.HasSuffix(e.fg.all()[e.fg.hits()-1].Path, "/scheduled_posts") {
		t.Fatal("要讀 scheduled_posts")
	}
	n := e.fg.hits()
	getOK(t, e, alice, "scheduled?page="+pageA)
	if e.fg.hits() != n {
		t.Fatal("60 秒內共用快取")
	}
}

func TestSettingsManagedPagesLimitsReads(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	code, out := e.as(boss, "POST", o1+"settings", `{"pages":[{"id":"`+pageB+`","name":"Brand B"}]}`)
	e.want(200, code, out, "設管理專頁")
	r := getOK(t, e, alice, "pages")
	pp := list(t, r["pages"])
	if len(pp) != 1 || pp[0].(map[string]any)["id"] != pageB || pp[0].(map[string]any)["name"] != "Brand B" {
		t.Fatalf("只管設定裡的專頁,名稱用設定取的:%v", pp)
	}
	code, out = e.as(alice, "GET", o1+"posts?page="+pageA, "")
	e.want(404, code, out, "沒管理的專頁")
	// 改設定後快取作廢
	code, out = e.as(boss, "POST", o1+"settings", `{"pages":[]}`)
	e.want(200, code, out, "全部管理")
	if n := len(list(t, getOK(t, e, alice, "pages")["pages"])); n != 2 {
		t.Fatalf("清單清空 = 全部:%d", n)
	}
}

package facebook

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"omixor-core/connectflow"
	"omixor-core/egress"
	"omixor-core/model"
	"omixor-core/orgcreds"
	"omixor-core/service"
	"omixor-core/snapcache"
)

// 讀取器:REST 路由與 MCP 工具共用(快取與節流都在這裡),權限(組織成員)在 resolve 檢查。
//
// 懶讀:有人要才打 Graph,沒有背景輪詢。同一份資料(組織 + 版本與憑證的指紋 + 種類 + 參數)在 TTL 內共用(專頁、貼文、排程 60 秒,成效 5 分鐘),
// 同時多個請求只打一次;手動重新整理(refresh)每個組織至少隔 10 秒;上游出錯或限流時回舊資料並標 stale(限流另標 rateLimited),
// 限流時等到 Retry-After(沒給就用預設)才再試。快取是單一程式內的,key 含組織(權限在查快取之前就檢查過);換憑證或版本 key 就變。

const (
	pagesTTL     = 60 * time.Second
	postsTTL     = 60 * time.Second
	postsInsTTL  = 5 * time.Minute // 含貼文成效時打得比較多,放久一點
	scheduledTTL = 60 * time.Second
	insightsTTL  = 5 * time.Minute

	maxWait      = 10 * time.Minute // 退避上限
	staleMax     = 24 * time.Hour   // 舊資料最多撐多久;更舊的不給,直接回錯誤
	readParallel = 5                // 同時向 Graph 讀幾個專頁
	postInsights = 10               // 貼文成效只讀前幾篇
)

var errNotConfigured = service.Fail(409, "Facebook is not connected for this organization: an organization admin must save the Page tokens credential first (organization integration settings)")

// Fresh 資料的新舊:讀不到上游時是舊資料(附原因)
type Fresh struct {
	FetchedAt   model.Time `json:"fetchedAt"`
	Stale       bool       `json:"stale"`
	RateLimited bool       `json:"rateLimited"`
	StaleReason string     `json:"staleReason,omitempty"`
}

// app 一個核心 service 對應一個:設定、憑證、快取、草稿與發佈都從這裡進(API 路由與 MCP 工具共用,appOf)
type app struct {
	svc   *service.Service
	docs  docs
	creds orgcreds.TokenSource
	now   func() time.Time

	snaps  *snapcache.Cache[any]
	gate   *snapcache.Gate // 組織 → 上次手動重新整理放行的時間
	flight singleflight.Group

	deadMu sync.Mutex
	dead   map[string]bool // 這次執行中確認過已被 Meta 淘汰的指標,之後不再問

	logins connectflow.Flow[metaTx] // 進行中的 Meta 登入(login.go)
}

var apps sync.Map // *service.Service → *app

func newApp(svc *service.Service) *app {
	now := func() time.Time { return svc.NowTime().Time }
	return &app{
		svc: svc, docs: docs{svc: svc}, creds: orgcreds.StoreSource{Store: svc.Store, Box: svc.Secrets}, now: now,
		snaps: snapcache.New[any](now, staleMax), gate: snapcache.NewGate(), dead: map[string]bool{},
		logins: connectflow.Flow[metaTx]{Label: "Meta", Cookie: bindCookie, CallbackPath: callbackPath, ReturnURL: consoleReturn},
	}
}

// installApp 建立 API 路由時呼叫:為這個 service 建一個並登記(取代舊的)
func installApp(s *service.Service) *app {
	a := newApp(s)
	apps.Store(s, a)
	return a
}

// appOf 這個 service 的 app;還沒建過(只掛 MCP 端點的測試)就現建一個
func appOf(s *service.Service) *app {
	if v, ok := apps.Load(s); ok {
		return v.(*app)
	}
	v, _ := apps.LoadOrStore(s, newApp(s))
	return v.(*app)
}

// dropOrg 設定或憑證改了、發佈或取消排程之後:這個組織的快取全部作廢
func (a *app) dropOrg(org string) { a.snaps.DropOrg(org) }

// scope 一次讀取的範圍:已驗證權限與設定,帶著要管理的專頁與它們的權杖
type scope struct {
	org   string
	set   Settings
	pages []credPage // 要管理的專頁(設定有清單就照清單,否則憑證裡全部)
	g     graph
	fp    string
}

// key 快取 key:以「組織|」開頭(dropOrg 才清得掉),加憑證與版本的指紋
func (s scope) key(parts ...string) string {
	return s.org + "|" + s.fp + "|" + strings.Join(parts, "|")
}

func (s scope) has(id string) (credPage, bool) {
	for _, p := range s.pages {
		if p.ID == id {
			return p, true
		}
	}
	return credPage{}, false
}

// memberOn 讀 Facebook 與讀寫草稿的門檻(REST 與 MCP 一致):組織成員,而且組織有開這個功能。
// 不看開關的:設定與 Meta 登入(先設定好才能開始用)、刪草稿與取消排程(收回,不會對外發出東西)
func (a *app) memberOn(p *model.Principal, org string) error {
	if err := a.svc.RequireViewer(p, org); err != nil {
		return err
	}
	return a.svc.RequireFeature(org, FeatureKey)
}

// resolve 檢查成員與功能開關、讀設定與憑證;發佈類另外檢查更高的權限
func (a *app) resolve(ctx context.Context, p *model.Principal, org string) (scope, error) {
	if err := a.memberOn(p, org); err != nil {
		return scope{}, err
	}
	return a.resolveOrg(ctx, org)
}

// resolveOrg 不檢查權限(呼叫前已檢查過)
func (a *app) resolveOrg(ctx context.Context, org string) (scope, error) {
	set, err := a.docs.load(org)
	if err != nil {
		return scope{}, err
	}
	cred, err := a.creds.Token(ctx, org, CredKind)
	if errors.Is(err, orgcreds.ErrNoCredential) {
		return scope{}, errNotConfigured
	}
	if err != nil {
		return scope{}, err
	}
	all, err := parseSecret(cred.Secret)
	if err != nil {
		return scope{}, service.Fail(500, "the stored Facebook credential is invalid; set it again")
	}
	pages := all
	if len(set.Pages) > 0 {
		pages = nil
		for _, ref := range set.Pages {
			for _, cp := range all {
				if cp.ID == ref.ID {
					pages = append(pages, cp)
				}
			}
		}
		if len(pages) == 0 {
			return scope{}, service.Fail(409, "none of the managed pages is in the saved credential; update the managed pages or the credential")
		}
	}
	return scope{org: org, set: set, pages: pages, g: newGraph(set.version(), a.now).withSecrets(all), fp: egress.Fingerprint(set.version() + "\x00" + cred.Secret)}, nil
}

// ---- 快取讀取 ----

// cachedRead 讀 key 的資料(refresh = 手動重新整理)。TTL 內共用;限流退避中不打上游;上游出錯時有不太舊的舊資料就回舊的
func cachedRead[T any](a *app, org, key string, ttl time.Duration, refresh bool, load func(context.Context) (T, error)) (T, Fresh, error) {
	now := a.now()
	cur, have := a.snaps.Get(key, "")
	if have && cur.Has && !a.due(cur, org, now, ttl, refresh) {
		return cur.Val.(T), fresh(cur.At, false, false, ""), nil
	}
	if have && cur.BackingOff(now) { // 限流退避中:不打上游
		return fallback[T](a, key, cur, now, errRateLimited, true)
	}
	v, err, _ := a.flight.Do(key, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.Background(), upstreamLimit) // 不受第一個呼叫者取消影響
		defer cancel()
		return load(ctx)
	})
	if err != nil {
		return fallback[T](a, key, cur, now, err, isRateLimited(err))
	}
	a.snaps.Put(key, v, now, "")
	t, _ := v.(T)
	return t, fresh(now, false, false, ""), nil
}

var errRateLimited = service.Fail(429, "%s rate limit reached; retry later", platformName)

func isRateLimited(err error) bool {
	ge, ok := asGraph(err)
	return ok && ge.limited
}

func fresh(at time.Time, stale, limited bool, reason string) Fresh {
	return Fresh{FetchedAt: model.Time{Time: at}, Stale: stale, RateLimited: limited, StaleReason: reason}
}

// due 要不要重打:過了 TTL,或手動重新整理、距資料取得超過間隔、而且這個組織的重新整理沒有被節流
func (a *app) due(e snapcache.Entry[any], org string, now time.Time, ttl time.Duration, refresh bool) bool {
	age := now.Sub(e.At)
	if age >= ttl {
		return true
	}
	return refresh && age >= snapcache.RefreshMinGap && a.gate.Allow(org, now)
}

// fallback 讀不到時:有不太舊的舊資料就給舊的(stale),限流再標 rateLimited 並附原因;沒有就回錯誤。限流時記下退避(沒有舊資料也留一筆)
func fallback[T any](a *app, key string, cur snapcache.Entry[any], now time.Time, err error, limited bool) (T, Fresh, error) {
	var zero T
	if limited {
		var wait time.Duration // 0 = 上游沒說,用預設
		if ge, ok := asGraph(err); ok {
			wait = ge.Wait
		}
		cur, _ = a.snaps.Backoff(key, "", now, snapcache.ClampWait(wait, maxWait), true)
	}
	if !cur.Has || now.Sub(cur.At) > staleMax {
		return zero, Fresh{}, err
	}
	t, _ := cur.Val.(T)
	return t, fresh(cur.At, true, limited, strings.TrimSpace(err.Error())), nil
}

// ---- 專頁 ----

// PagesResult GET pages 與 fb_pages 的輸出
type PagesResult struct {
	Connected  bool   `json:"connected"`
	APIVersion string `json:"apiVersion"`
	Pages      []Page `json:"pages"`
	Fresh
}

func (a *app) pagesKey(sc scope) string { return sc.key("pages") }

// Pages 管理中專頁的資料(名稱、讚數、追蹤數)。每個專頁各自讀,讀不到的帶 error;全部都讀不到才算整個失敗
func (a *app) Pages(ctx context.Context, p *model.Principal, org string, refresh bool) (*PagesResult, error) {
	sc, err := a.resolve(ctx, p, org)
	if err != nil {
		return nil, err
	}
	return a.pages(sc, refresh)
}

func (a *app) pages(sc scope, refresh bool) (*PagesResult, error) {
	list, fr, err := cachedRead(a, sc.org, a.pagesKey(sc), pagesTTL, refresh, func(ctx context.Context) ([]Page, error) { return a.loadPages(ctx, sc) })
	if err != nil {
		return nil, err
	}
	return &PagesResult{Connected: true, APIVersion: sc.set.version(), Pages: list, Fresh: fr}, nil
}

func (a *app) loadPages(ctx context.Context, sc scope) ([]Page, error) {
	out := make([]Page, len(sc.pages))
	errs := make([]error, len(sc.pages))
	parallel(len(sc.pages), func(i int) {
		pg, err := a.loadPage(ctx, sc, sc.pages[i])
		out[i], errs[i] = pg, err
	})
	var first error
	failed := 0
	for i, err := range errs {
		if err != nil {
			failed++
			if first == nil {
				first = err
			}
			out[i] = Page{ID: sc.pages[i].ID, Name: sc.name(sc.pages[i].ID, ""), Error: err.Error()}
		}
	}
	if failed == len(out) && first != nil {
		return nil, first
	}
	return out, nil
}

func (a *app) loadPage(ctx context.Context, sc scope, cp credPage) (Page, error) {
	obj, err := sc.g.get(ctx, cp.Token, "/"+cp.ID, url.Values{"fields": {pageFields}})
	if err != nil {
		return Page{}, err
	}
	pg := parsePage(obj)
	pg.ID = cp.ID
	pg.Name = sc.name(cp.ID, pg.Name)
	return pg, nil
}

// name 專頁的顯示名稱:設定裡取的優先,其次 Graph 回的,最後是 id
func (s scope) name(id, graphName string) string {
	if l := s.set.label(id); l != "" {
		return l
	}
	if graphName != "" {
		return graphName
	}
	return id
}

// parallel 對 0 到 n-1 各呼叫一次 f,最多 readParallel 個同時;全部做完才回來
func parallel(n int, f func(i int)) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, readParallel)
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			f(i)
		}()
	}
	wg.Wait()
}

// known 已經讀過的專頁資料(只看快取,不打上游);沒有回 nil
func (a *app) known(sc scope) map[string]Page {
	e, ok := a.snaps.Get(a.pagesKey(sc), "")
	if !ok || !e.Has {
		return nil
	}
	list, _ := e.Val.([]Page)
	out := map[string]Page{}
	for _, pg := range list {
		out[pg.ID] = pg
	}
	return out
}

// target 一個要讀的專頁
type target struct {
	credPage
	Name string
}

// targets ref(專頁 id 或名稱,不分大小寫)→ 要讀的專頁;空白 = 管理中的全部。找不到回 404 並列出可用的
func (a *app) targets(ctx context.Context, sc scope, ref string) ([]target, error) {
	ref = strings.TrimSpace(ref)
	known := a.known(sc)
	nameOf := func(id string) string {
		if pg, ok := known[id]; ok {
			return pg.Name
		}
		return sc.name(id, "")
	}
	if ref == "" {
		out := make([]target, 0, len(sc.pages))
		for _, cp := range sc.pages {
			out = append(out, target{cp, nameOf(cp.ID)})
		}
		return out, nil
	}
	if cp, ok := sc.has(ref); ok {
		return []target{{cp, nameOf(cp.ID)}}, nil
	}
	// 用名稱找:要知道各專頁的名稱,沒讀過就讀一次(有快取)
	if res, err := a.pages(sc, false); err == nil {
		for _, pg := range res.Pages {
			if strings.EqualFold(pg.Name, ref) {
				if cp, ok := sc.has(pg.ID); ok {
					return []target{{cp, pg.Name}}, nil
				}
			}
		}
	}
	return nil, service.Fail(404, "Page %s not found. Available: %s", ref, a.available(sc))
}

func (a *app) available(sc scope) string {
	known := a.known(sc)
	var names []string
	for _, cp := range sc.pages {
		n := sc.name(cp.ID, "")
		if pg, ok := known[cp.ID]; ok {
			n = pg.Name
		}
		names = append(names, n+" ("+cp.ID+")")
	}
	return strings.Join(names, ", ")
}

// perPage 對每個目標專頁各讀一份(各自快取、各自標新舊)。只有一個目標而且失敗:整個回錯誤(畫面能顯示 429 與原因);
// 多個目標:失敗的專頁帶 error,其他照常
func perPage[T any](ctx context.Context, a *app, sc scope, ts []target, ttl time.Duration, refresh bool, key func(target) string, load func(context.Context, target) (T, error), fill func(t target, v T, fr Fresh, errText string)) error {
	type res struct {
		v   T
		fr  Fresh
		err error
	}
	rs := make([]res, len(ts))
	parallel(len(ts), func(i int) {
		t := ts[i]
		v, fr, err := cachedRead(a, sc.org, key(t), ttl, refresh, func(c context.Context) (T, error) { return load(c, t) })
		rs[i] = res{v, fr, err}
	})
	if len(ts) == 1 && rs[0].err != nil {
		return rs[0].err
	}
	for i, t := range ts {
		msg := ""
		if rs[i].err != nil {
			msg = rs[i].err.Error()
		}
		fill(t, rs[i].v, rs[i].fr, msg)
	}
	return nil
}

// ---- 貼文與排程貼文 ----

// PagePosts 一個專頁的貼文
type PagePosts struct {
	PageID    string `json:"pageId"`
	PageName  string `json:"pageName"`
	Posts     []Post `json:"posts"`
	Scheduled []Post `json:"scheduled"`
	Error     string `json:"error,omitempty"`
	Fresh
}

// PostsResult GET posts、GET scheduled 的輸出
type PostsResult struct {
	Pages []PagePosts `json:"pages"`
}

// PostsQuery 貼文查詢
type PostsQuery struct {
	Page      string
	Limit     int // 1 到 50,預設 10
	Insights  bool
	Refresh   bool
	Scheduled bool // 同時帶排程貼文(MCP fb_posts 用)
}

func clampLimit(n int) int {
	if n == 0 {
		n = 10
	}
	return min(50, max(1, n))
}

// Posts 最近貼文(含心情、留言、分享數;Insights 時前 10 篇另外讀觸及、點擊、心情分類)
func (a *app) Posts(ctx context.Context, p *model.Principal, org string, q PostsQuery) (*PostsResult, error) {
	sc, err := a.resolve(ctx, p, org)
	if err != nil {
		return nil, err
	}
	ts, err := a.targets(ctx, sc, q.Page)
	if err != nil {
		return nil, err
	}
	limit := clampLimit(q.Limit)
	ttl := postsTTL
	if q.Insights {
		ttl = postsInsTTL
	}
	out := &PostsResult{Pages: make([]PagePosts, 0, len(ts))}
	idx := map[string]int{}
	err = perPage(ctx, a, sc, ts, ttl, q.Refresh,
		func(t target) string {
			return sc.key("posts", t.ID, strconv.Itoa(limit), strconv.FormatBool(q.Insights))
		},
		func(c context.Context, t target) ([]Post, error) { return a.loadPosts(c, sc, t, limit, q.Insights) },
		func(t target, v []Post, fr Fresh, msg string) {
			idx[t.ID] = len(out.Pages)
			out.Pages = append(out.Pages, PagePosts{PageID: t.ID, PageName: t.Name, Posts: nonNil(v), Scheduled: []Post{}, Error: msg, Fresh: fr})
		})
	if err != nil {
		return nil, err
	}
	if q.Scheduled {
		a.attachScheduled(ctx, sc, ts, out, idx, q.Refresh)
	}
	return out, nil
}

// attachScheduled 排程貼文接在各專頁後面;讀不到只記在 error(貼文本身已讀到)
func (a *app) attachScheduled(ctx context.Context, sc scope, ts []target, out *PostsResult, idx map[string]int, refresh bool) {
	note := func(pp *PagePosts, msg string) {
		pp.Scheduled = nonNil(pp.Scheduled)
		if msg != "" && pp.Error == "" {
			pp.Error = msg
		}
	}
	err := perPage(ctx, a, sc, ts, scheduledTTL, refresh,
		func(t target) string { return sc.key("scheduled", t.ID) },
		func(c context.Context, t target) ([]Post, error) { return a.loadScheduled(c, sc, t) },
		func(t target, v []Post, _ Fresh, msg string) {
			pp := &out.Pages[idx[t.ID]]
			pp.Scheduled = v
			note(pp, msg)
		})
	if err != nil { // 只有一個專頁而且讀不到
		for i := range out.Pages {
			note(&out.Pages[i], err.Error())
		}
	}
}

// scheduledAccess 排程清單的門檻:功能關掉時組織管理員仍然能看,才找得到要取消的排程貼文
func (a *app) scheduledAccess(p *model.Principal, org string) error {
	err := a.memberOn(p, org)
	if err != nil && a.svc.RequireOrgAdmin(p, org) == nil {
		return nil
	}
	return err
}

// Scheduled 已排程貼文(排程時間早的在前)
func (a *app) Scheduled(ctx context.Context, p *model.Principal, org, page string, refresh bool) (*PostsResult, error) {
	if err := a.scheduledAccess(p, org); err != nil {
		return nil, err
	}
	sc, err := a.resolveOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	ts, err := a.targets(ctx, sc, page)
	if err != nil {
		return nil, err
	}
	out := &PostsResult{Pages: make([]PagePosts, 0, len(ts))}
	err = perPage(ctx, a, sc, ts, scheduledTTL, refresh,
		func(t target) string { return sc.key("scheduled", t.ID) },
		func(c context.Context, t target) ([]Post, error) { return a.loadScheduled(c, sc, t) },
		func(t target, v []Post, fr Fresh, msg string) {
			out.Pages = append(out.Pages, PagePosts{PageID: t.ID, PageName: t.Name, Posts: []Post{}, Scheduled: nonNil(v), Error: msg, Fresh: fr})
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func sortScheduled(l []Post) {
	key := func(p Post) string {
		if p.ScheduledTime == nil {
			return "~"
		}
		return *p.ScheduledTime
	}
	sort.SliceStable(l, func(i, j int) bool { return key(l[i]) < key(l[j]) })
}

func nonNil[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

func (a *app) loadPosts(ctx context.Context, sc scope, t target, limit int, withInsights bool) ([]Post, error) {
	raw, err := sc.g.getAll(ctx, t.Token, "/"+t.ID+"/posts", url.Values{"fields": {postFields}, "limit": {strconv.Itoa(min(limit, 100))}}, 3, limit)
	if err != nil {
		return nil, err
	}
	posts := make([]Post, 0, len(raw))
	for _, d := range raw {
		posts = append(posts, parsePost(d, t.ID))
	}
	if withInsights {
		n := min(len(posts), postInsights)
		errs := make([]error, n)
		parallel(n, func(i int) {
			m, err := a.fetchMetrics(ctx, sc.g, t.Token, posts[i].ID, postMetrics, url.Values{"period": {"lifetime"}}, false)
			posts[i].Insights, errs[i] = m, err
		})
		for _, err := range errs {
			if err != nil {
				return nil, err
			}
		}
	}
	return posts, nil
}

func (a *app) loadScheduled(ctx context.Context, sc scope, t target) ([]Post, error) {
	raw, err := sc.g.getAll(ctx, t.Token, "/"+t.ID+"/scheduled_posts", url.Values{"fields": {scheduledFields}, "limit": {"50"}}, 3, 0)
	if err != nil {
		return nil, err
	}
	list := make([]Post, 0, len(raw))
	for _, d := range raw {
		po := parsePost(d, t.ID)
		po.IsPublished = false
		list = append(list, po)
	}
	sortScheduled(list)
	return list, nil
}

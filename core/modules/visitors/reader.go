package visitors

import (
	"context"
	"errors"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	"omixor-core/egress"
	"omixor-core/model"
	"omixor-core/orgcreds"
	"omixor-core/service"
	"omixor-core/snapcache"
)

// 讀取器:REST 路由與 MCP 工具共用(快取與節流都在這裡)。
//
// 懶讀:有人要才打網站,沒有背景輪詢。同一份資料(組織 + 憑證與網址的指紋 + 範圍)60 秒內共用、同時多個請求只打一次;
// 手動重新整理(refresh)每個組織至少隔 10 秒;上游出錯或限流(429)時回舊資料並標 stale(限流另標 rateLimited),限流時等到 Retry-After 才再試。
// 快取是單一程式內的,key 含組織(權限在查快取之前就檢查過);換憑證或換網址 key 就變,不會拿到舊憑證看過的內容。

const (
	maxWait       = 10 * time.Minute // 退避上限
	staleMax      = 24 * time.Hour   // 舊資料最多撐多久;更舊的不給,直接回錯誤
	upstreamLimit = 30 * time.Second // 一次讀取上游的總時限(含等待別人的讀取)
)

var (
	errNotConfigured = service.Fail(409, "The website is not configured for this organization: an organization admin must set the website URL and save an admin token first")
	errNoRange       = service.Fail(400, "range must be one of all, 30m, 12h, 1d, 7d")
)

// 快取的型別:資料、取得時間、(限流時)退避到什麼時候;這個服務的 key 已含憑證與網址的指紋,所以簽章固定為空
type snap = snapcache.Entry[SiteOverview]

// reader 網站訪客讀取器
type reader struct {
	svc   *service.Service
	docs  docs
	creds orgcreds.TokenSource
	now   func() time.Time
	doer  func() egress.Doer // 每次讀取時取(維運設定可能換了)

	snaps  *snapcache.Cache[SiteOverview]
	gate   *snapcache.Gate // 組織 → 上次手動重新整理放行的時間
	flight singleflight.Group
}

func newReader(svc *service.Service) *reader {
	now := func() time.Time { return svc.NowTime().Time }
	return &reader{
		svc: svc, docs: docs{svc: svc}, creds: orgcreds.StoreSource{Store: svc.Store, Box: svc.Secrets},
		now: now, doer: sharedDoer,
		snaps: snapcache.New[SiteOverview](now, staleMax), gate: snapcache.NewGate(),
	}
}

// scope 一次讀取的範圍:已驗證權限與設定,帶著憑證
type scope struct {
	org, base, token, rng string
}

// key 快取 key:組織、網址與憑證的指紋、範圍。以「組織|」開頭,dropOrg 才清得掉
func (s scope) key() string {
	return s.org + "|" + egress.Fingerprint(s.base+"\x00"+s.token) + "|" + s.rng
}

// resolve 檢查成員、功能開關、範圍、設定與憑證
func (r *reader) resolve(ctx context.Context, p *model.Principal, org, rng string) (scope, error) {
	if err := r.svc.RequireViewer(p, org); err != nil {
		return scope{}, err
	}
	if err := r.svc.RequireFeature(org, toolFeature); err != nil {
		return scope{}, err
	}
	if rng == "" {
		rng = defaultRange
	}
	if !validRange(rng) {
		return scope{}, errNoRange
	}
	set, err := r.docs.load(org)
	if err != nil {
		return scope{}, err
	}
	if !set.Configured() {
		return scope{}, errNotConfigured
	}
	cred, err := r.creds.Token(ctx, org, CredKind)
	if errors.Is(err, orgcreds.ErrNoCredential) {
		return scope{}, errNotConfigured
	}
	if err != nil {
		return scope{}, err
	}
	return scope{org: org, base: set.BaseURL, token: cred.Secret, rng: rng}, nil
}

// Overview 讀某個範圍的統計(refresh = 手動重新整理)。rng 空白 = 1d
func (r *reader) Overview(ctx context.Context, p *model.Principal, org, rng string, refresh bool) (*View, error) {
	sc, err := r.resolve(ctx, p, org, rng)
	if err != nil {
		return nil, err
	}
	key, now := sc.key(), r.now()
	cur, have := r.snaps.Get(key, "")
	if have && cur.Has && !r.due(cur, org, now, refresh) {
		return newView(cur.Val, sc.rng, cur.At, false, false), nil
	}
	if have && cur.BackingOff(now) { // 限流退避中:不打上游
		return r.fallback(key, cur, sc.rng, now, errRateLimited, true)
	}
	v, err, _ := r.flight.Do(key, func() (any, error) { return r.load(sc) })
	if err != nil {
		return r.fallback(key, cur, sc.rng, now, err, isRateLimited(err))
	}
	o := v.(SiteOverview)
	r.snaps.Put(key, o, now, "")
	return newView(o, sc.rng, now, false, false), nil
}

var errRateLimited = service.Fail(429, "%s rate limit reached; retry later", platformName)

func isRateLimited(err error) bool {
	se, ok := asStatus(err)
	return ok && se.rateLimited()
}

// due 要不要重打:過了 TTL,或手動重新整理、距資料取得超過間隔、而且這個組織的重新整理沒有被節流
func (r *reader) due(e snap, org string, now time.Time, refresh bool) bool {
	age := now.Sub(e.At)
	if age >= snapcache.SnapshotTTL {
		return true
	}
	return refresh && age >= snapcache.RefreshMinGap && r.gate.Allow(org, now)
}

// load 向網站讀一次(同 key 只跑一次;用不受呼叫者取消影響的 context,免得第一個呼叫者離開讓其他人一起失敗)
func (r *reader) load(sc scope) (SiteOverview, error) {
	ctx, cancel := context.WithTimeout(context.Background(), upstreamLimit)
	defer cancel()
	return fetchOverview(ctx, r.doer(), r.now, sc.base, sc.token, sc.rng)
}

// fallback 讀不到時:有不太舊的舊資料就給舊的(stale),限流再標 rateLimited,並附上原因;沒有就回錯誤。
// 限流時記下退避(沒有舊資料也留一筆退避記錄)
func (r *reader) fallback(key string, cur snap, rng string, now time.Time, err error, limited bool) (*View, error) {
	if limited {
		var wait time.Duration // 0 = 上游沒說,用預設
		if se, ok := asStatus(err); ok {
			wait = se.Wait
		}
		cur, _ = r.snaps.Backoff(key, "", now, snapcache.ClampWait(wait, maxWait), true)
	}
	if !cur.Has || now.Sub(cur.At) > staleMax {
		return nil, err
	}
	v := newView(cur.Val, rng, cur.At, true, limited)
	v.StaleReason = reasonOf(err)
	return v, nil
}

// reasonOf 給畫面的原因(錯誤本來就是對外安全的句子)
func reasonOf(err error) string { return strings.TrimSpace(err.Error()) }

// dropOrg 設定改了:這個組織的快取全部作廢
func (r *reader) dropOrg(org string) { r.snaps.DropOrg(org) }

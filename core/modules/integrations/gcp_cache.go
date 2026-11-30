package integrations

import (
	"errors"
	"omixor-core/snapcache"
	"time"

	"golang.org/x/sync/singleflight"
)

// 快取滿了時丟掉多久以前的資料(共用快取零件 snapcache 的淘汰門檻)
const cacheEvictAfter = 10 * snapcache.SnapshotTTL

// GCP 讀取的快取:懶讀(有人要才打 Google,沒有背景輪詢),同一份資料 60 秒內共用、同時多個請求只打一次;
// 手動重新整理至少間隔 10 秒;上游限流(429、配額)時回舊資料並標 rateLimited,等一陣子才再試。
// 快取是單一程式內的,key 含組織(不同組織不會看到彼此的快取;權限在查快取之前就檢查過)。

// gcpRateLimit 上游限流:err 是可以直接對外的 429;Wait 是建議等多久(沒給 = 預設)
type gcpRateLimit struct {
	err  error
	Wait time.Duration
}

func (r *gcpRateLimit) Error() string { return r.err.Error() }
func (r *gcpRateLimit) Unwrap() error { return r.err }

// gcpCache 快取的值是各種型別,所以存 any;gcpFetch 取出時還原成呼叫端的型別
type gcpCache struct {
	*snapcache.Cache[any]
	now    func() time.Time
	flight singleflight.Group
}

func newGCPCache(now func() time.Time) *gcpCache {
	return &gcpCache{Cache: snapcache.New[any](now, cacheEvictAfter), now: now}
}

// gcpResult 一次讀取的結果
type gcpResult[T any] struct {
	Val         T
	At          time.Time // 這份資料取得的時間
	Stale       bool      // 資料超過 TTL(上游限流時只能給舊的)
	RateLimited bool
}

// gcpFetch 取 key 的資料:新的直接給;force(重新整理)在間隔內也直接給;否則呼叫 fn(同 key 只跑一次)。
// fn 回 *gcpRateLimit 時:有舊資料給舊的(RateLimited),沒有就回 429
func gcpFetch[T any](c *gcpCache, key string, force bool, fn func() (T, error)) (gcpResult[T], error) {
	now := c.now()
	e, have := c.Get(key, "")
	if have && e.Has && !gcpDue(e, now, force) {
		return gcpResult[T]{Val: e.Val.(T), At: e.At}, nil
	}
	if have && e.BackingOff(now) { // 退避中:不打上游
		return gcpLimited[T](e, errGCPRateLimited)
	}
	v, err, _ := c.flight.Do(key, func() (any, error) { return fn() })
	var rl *gcpRateLimit
	switch {
	case errors.As(err, &rl):
		e, _ = c.Backoff(key, "", now, snapcache.ClampWait(rl.Wait, 0), true)
		return gcpLimited[T](e, rl.err)
	case err != nil:
		return gcpResult[T]{}, err
	}
	c.Put(key, v, now, "")
	return gcpResult[T]{Val: v.(T), At: now}, nil
}

// gcpDue 資料要不要重打:過了 TTL,或手動重新整理且距上次超過間隔
func gcpDue(e snapcache.Entry[any], now time.Time, force bool) bool {
	age := now.Sub(e.At)
	return age >= snapcache.SnapshotTTL || (force && age >= snapcache.RefreshMinGap)
}

// gcpLimited 限流時的回應:有舊資料就給舊的(Stale + RateLimited),沒有就回 429(rateErr)
func gcpLimited[T any](e snapcache.Entry[any], rateErr error) (gcpResult[T], error) {
	if !e.Has {
		return gcpResult[T]{}, rateErr
	}
	return gcpResult[T]{Val: e.Val.(T), At: e.At, Stale: true, RateLimited: true}, nil
}

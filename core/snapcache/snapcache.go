// Package snapcache 唯讀外部服務(GitHub、GitLab、GCP、網站訪客)共用的快取零件:
// 同一份資料 60 秒內共用、手動重新整理每個組織至少隔 10 秒、上游限流(Retry-After)時記下退避時間並回舊資料。
// 「什麼時候回舊資料、怎麼標 rateLimited」各服務的輸出格式不同,留在各自的 reader;這裡只放存取、節流、退避與淘汰。
package snapcache

import (
	"strings"
	"sync"
	"time"
)

// 快取與節流的預設值
const (
	SnapshotTTL     = 60 * time.Second // 快照多久內共用
	RefreshMinGap   = 10 * time.Second // 手動重新整理的最小間隔
	DefaultRateWait = 60 * time.Second // 限流但上游沒說等多久時
	MaxEntries      = 256
)

// Entry 一筆快取。Has = false 表示只有退避記錄(限流時還沒有任何資料)
type Entry[T any] struct {
	Val   T
	Has   bool
	At    time.Time // 這份資料取得的時間
	Sig   string    // 取得時的設定簽章(追蹤清單、憑證…);簽章變了這筆就不能用
	Until time.Time // 限流退避到什麼時候;零值 = 沒有
}

// BackingOff 現在是不是還在退避
func (e Entry[T]) BackingOff(now time.Time) bool { return now.Before(e.Until) }

// Cache 有上限的記憶體快取;key 慣例以「組織|」開頭,DropOrg 才清得掉
type Cache[T any] struct {
	now        func() time.Time
	evictAfter time.Duration // 滿了時,資料取得超過這麼久且不在退避的先丟
	mu         sync.Mutex
	m          map[string]Entry[T]
}

// New evictAfter:快取滿了時,先丟資料取得超過這麼久、而且不在退避的(各服務舊資料最多撐多久不同)
func New[T any](now func() time.Time, evictAfter time.Duration) *Cache[T] {
	return &Cache[T]{now: now, evictAfter: evictAfter, m: map[string]Entry[T]{}}
}

// Get 取 key 的快取;簽章不同視為沒有
func (c *Cache[T]) Get(key, sig string) (Entry[T], bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	return e, ok && e.Sig == sig
}

// Put 存一份新資料(同時清掉退避記錄)
func (c *Cache[T]) Put(key string, val T, at time.Time, sig string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(key, Entry[T]{Val: val, Has: true, At: at, Sig: sig})
}

func (c *Cache[T]) putLocked(key string, e Entry[T]) {
	if _, exists := c.m[key]; !exists && len(c.m) >= MaxEntries {
		c.evictLocked()
	}
	c.m[key] = e
}

// Backoff 記下限流:舊資料保留,到 now+wait 前不再打上游。create = true 時沒有舊資料也留一筆退避記錄;
// 沒記成(沒有可用的舊資料且不建立)回 false
func (c *Cache[T]) Backoff(key, sig string, now time.Time, wait time.Duration, create bool) (Entry[T], bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || e.Sig != sig {
		if !create {
			return Entry[T]{}, false
		}
		e = Entry[T]{Sig: sig}
	}
	e.Until = now.Add(wait)
	c.putLocked(key, e)
	return e, true
}

// ClampWait 限流要等多久:沒給(≤ 0)用預設;max > 0 時設上限
func ClampWait(wait, max time.Duration) time.Duration {
	if wait <= 0 {
		wait = DefaultRateWait
	}
	if max > 0 {
		wait = min(wait, max)
	}
	return wait
}

// evictLocked 滿了:先丟過期很久且不在退避的,還是滿就丟最舊的
func (c *Cache[T]) evictLocked() {
	now := c.now()
	oldest, oldestKey := now, ""
	for k, e := range c.m {
		if now.Sub(e.At) > c.evictAfter && now.After(e.Until) {
			delete(c.m, k)
		} else if e.At.Before(oldest) || oldestKey == "" {
			oldest, oldestKey = e.At, k
		}
	}
	if len(c.m) >= MaxEntries && oldestKey != "" {
		delete(c.m, oldestKey)
	}
}

// DropOrg 設定改了:這個組織的快取全部作廢
func (c *Cache[T]) DropOrg(org string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.m {
		if strings.HasPrefix(k, org+"|") {
			delete(c.m, k)
		}
	}
}

// Gate 手動重新整理的節流:同一個鍵(組織)在 RefreshMinGap 內只放行一次
type Gate struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func NewGate() *Gate { return &Gate{last: map[string]time.Time{}} }

// Recent 距上次記錄是否還不到 RefreshMinGap
func (g *Gate) Recent(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	last, ok := g.last[key]
	return ok && now.Sub(last) < RefreshMinGap
}

// Mark 記下這次向上游讀的時間
func (g *Gate) Mark(key string, now time.Time) {
	g.mu.Lock()
	g.last[key] = now
	g.mu.Unlock()
}

// Allow 不在間隔內就放行並記下;間隔內回 false
func (g *Gate) Allow(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if last, ok := g.last[key]; ok && now.Sub(last) < RefreshMinGap {
		return false
	}
	g.last[key] = now
	return true
}

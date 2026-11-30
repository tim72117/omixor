package snapcache

import (
	"fmt"
	"testing"
	"time"
)

func TestSnapshotCacheSigAndBackoff(t *testing.T) {
	now := time.Unix(1000, 0)
	c := New[string](func() time.Time { return now }, 10*SnapshotTTL)
	if _, ok := c.Get("o|a", "s1"); ok {
		t.Fatal("空快取不該命中")
	}
	if _, ok := c.Backoff("o|a", "s1", now, time.Minute, false); ok {
		t.Fatal("沒有舊資料又不建立:不該記退避")
	}
	c.Put("o|a", "v1", now, "s1")
	if e, ok := c.Get("o|a", "s1"); !ok || e.Val != "v1" || !e.Has {
		t.Fatalf("%+v %v", e, ok)
	}
	if _, ok := c.Get("o|a", "s2"); ok {
		t.Fatal("簽章不同不該命中")
	}
	e, ok := c.Backoff("o|a", "s1", now, time.Minute, false)
	if !ok || e.Val != "v1" || !e.BackingOff(now.Add(59*time.Second)) || e.BackingOff(now.Add(time.Minute)) {
		t.Fatalf("%+v %v", e, ok)
	}
	c.Put("o|a", "v2", now, "s1") // 新資料清掉退避
	if e, _ := c.Get("o|a", "s1"); e.BackingOff(now) {
		t.Fatal("put 後不該還在退避")
	}
	// create:沒有資料也留退避記錄
	e, ok = c.Backoff("o|b", "", now, time.Minute, true)
	if !ok || e.Has || !e.BackingOff(now) {
		t.Fatalf("%+v %v", e, ok)
	}
}

func TestSnapshotCacheDropOrgAndEvict(t *testing.T) {
	now := time.Unix(1000, 0)
	c := New[int](func() time.Time { return now }, 10*SnapshotTTL)
	c.Put("a|1", 1, now, "")
	c.Put("ab|1", 2, now, "")
	c.DropOrg("a")
	if _, ok := c.Get("a|1", ""); ok {
		t.Fatal("a 組織應清掉")
	}
	if _, ok := c.Get("ab|1", ""); !ok {
		t.Fatal("前綴相近的別的組織不能被清")
	}
	for i := range MaxEntries + 10 {
		c.Put(fmt.Sprintf("x|%d", i), i, now.Add(time.Duration(i)*time.Second), "")
	}
	c.mu.Lock()
	n := len(c.m)
	c.mu.Unlock()
	if n > MaxEntries {
		t.Fatalf("超過上限:%d", n)
	}
	if _, ok := c.Get(fmt.Sprintf("x|%d", MaxEntries+9), ""); !ok {
		t.Fatal("最新的要留著")
	}
}

func TestClampWaitAndRefreshGate(t *testing.T) {
	if ClampWait(0, 0) != DefaultRateWait || ClampWait(time.Hour, 0) != time.Hour || ClampWait(time.Hour, 10*time.Minute) != 10*time.Minute {
		t.Fatal("ClampWait")
	}
	now := time.Unix(1000, 0)
	g := NewGate()
	if g.Recent("o", now) {
		t.Fatal("沒記過不算 recent")
	}
	if !g.Allow("o", now) || g.Allow("o", now.Add(RefreshMinGap-time.Second)) || !g.Allow("o", now.Add(RefreshMinGap)) {
		t.Fatal("allow 間隔")
	}
	g.Mark("p", now)
	if !g.Recent("p", now.Add(time.Second)) || g.Recent("p", now.Add(RefreshMinGap)) {
		t.Fatal("recent")
	}
}

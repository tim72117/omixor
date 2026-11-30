// Package ratelimit 固定視窗的頻率限制:在記憶體裡,每個鍵一個上限、全部合計一個上限,視窗 1 分鐘。
// 失敗計數(failCounter)與 log 去重(httperr/throttle)語意不同,不在這裡。
package ratelimit

import (
	"sync"
	"time"
)

// Span 一個視窗的長度
const Span = time.Minute

// Window 固定視窗的頻率限制;零值可用。只有放行的請求才佔名額,所以 map 不會超過 totalMax 個鍵。
// 上限由呼叫端每次傳入(設定可以隨時改);時間也由呼叫端傳入(測試可注入)。
type Window struct {
	mu     sync.Mutex
	window time.Time
	per    map[string]int
	all    int
}

// Allow 這個鍵與全部都還有名額就佔一個並回 true
func (r *Window) Allow(now time.Time, key string, perMax, totalMax int) bool {
	_, ok := r.Take(now, key, perMax, totalMax)
	return ok
}

// Take 同 Allow,另回這次記在哪個視窗(Refund 用)
func (r *Window) Take(now time.Time, key string, perMax, totalMax int) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.per == nil || now.Sub(r.window) >= Span {
		r.window, r.per, r.all = now, map[string]int{}, 0
	}
	if r.per[key] >= perMax || r.all >= totalMax {
		return r.window, false
	}
	r.per[key]++
	r.all++
	return r.window, true
}

// Refund 退回 Take 佔的那一個名額;視窗已經換掉就不用退
func (r *Window) Refund(window time.Time, key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.window.Equal(window) || r.per[key] <= 0 {
		return
	}
	if r.per[key]--; r.per[key] == 0 {
		delete(r.per, key)
	}
	r.all--
}

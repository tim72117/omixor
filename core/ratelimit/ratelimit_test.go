package ratelimit

import (
	"testing"
	"time"
)

func TestPerKeyAndTotal(t *testing.T) {
	now := time.Unix(1000, 0)
	var w Window
	if !w.Allow(now, "a", 2, 3) || !w.Allow(now, "a", 2, 3) {
		t.Fatal("前兩次要放行")
	}
	if w.Allow(now, "a", 2, 3) {
		t.Fatal("超過每個鍵的上限要擋")
	}
	if !w.Allow(now, "b", 2, 3) {
		t.Fatal("別的鍵有自己的名額")
	}
	if w.Allow(now, "c", 2, 3) {
		t.Fatal("全部合計滿了要擋")
	}
}

func TestWindowRollover(t *testing.T) {
	now := time.Unix(1000, 0)
	var w Window
	w.Allow(now, "a", 1, 1)
	if w.Allow(now.Add(Span-time.Second), "a", 1, 1) {
		t.Fatal("視窗內要擋")
	}
	if !w.Allow(now.Add(Span), "a", 1, 1) {
		t.Fatal("視窗過了要重算")
	}
}

func TestRefund(t *testing.T) {
	now := time.Unix(1000, 0)
	var w Window
	win, ok := w.Take(now, "a", 1, 1)
	if !ok || w.Allow(now, "a", 1, 1) {
		t.Fatal("第一次放行、第二次擋")
	}
	w.Refund(win, "a")
	if !w.Allow(now, "a", 1, 1) {
		t.Fatal("退回後要有名額")
	}
	later := now.Add(Span)
	w.Allow(later, "a", 1, 1) // 換到新視窗
	w.Refund(win, "a")        // 舊視窗的:不退
	if w.Allow(later, "a", 1, 1) {
		t.Fatal("舊視窗的退回不能影響新視窗")
	}
	w.Refund(win, "zzz") // 沒佔過的鍵:不出錯也不減
}

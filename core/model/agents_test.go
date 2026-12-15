package model

import (
	"testing"
	"time"
)

// 存放處裡超出範圍的舊資料:下次時間仍在起算點之後,不會一直到期
func TestRoutineNextRunWithBadStoredTime(t *testing.T) {
	base := time.Date(2026, 3, 4, 10, 0, 0, 0, time.Local)
	for _, r := range []AgentRoutine{
		{Kind: "weekly", Hour: 9},
		{Kind: "weekly", Weekday: 8, Hour: 9},
		{Kind: "daily", Hour: 24},
		{Kind: "daily", Hour: 9, Minute: 60},
	} {
		r.CreatedAt = Time{Time: base}
		if next := r.NextRun(); !next.After(base) {
			t.Errorf("%+v:下次 %v 要在 %v 之後", r, next, base)
		}
	}
}

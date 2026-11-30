package pipeline

import (
	"testing"
	"time"
)

// 取消只能靠心跳的 409 得知:不指定間隔時最多 20 秒一次,短租約仍是 1/3(至少 1 秒)
func TestHeartbeatEvery(t *testing.T) {
	for _, c := range []struct {
		set   time.Duration
		lease int
		want  time.Duration
	}{
		{0, 600, 20 * time.Second},
		{0, 0, 20 * time.Second},
		{0, 30, 10 * time.Second},
		{0, 1, time.Second},
		{50 * time.Millisecond, 600, 50 * time.Millisecond},
	} {
		if got := heartbeatEvery(c.set, c.lease); got != c.want {
			t.Errorf("heartbeatEvery(%v, %d) = %v,要 %v", c.set, c.lease, got, c.want)
		}
	}
}

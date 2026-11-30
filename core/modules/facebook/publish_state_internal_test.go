package facebook

import (
	"errors"
	"fmt"
	"testing"

	"omixor-core/egress"
	"omixor-core/service"
)

// 只有「確定沒發出去」的錯誤可以讓草稿回到 draft
func TestRejectedOnlyWhenCertainlyNotPosted(t *testing.T) {
	graphFail := func(status, code int) error { return newGraphErr(status, code, 0, "x", 0, nil) }
	transport := func(kind error) error {
		return &transportErr{public: service.Fail(502, "x"), cause: fmt.Errorf("wrapped: %w", kind)}
	}
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"Graph 拒絕內容": {graphFail(400, 368), true},
		"限流":         {graphFail(400, 32), true},
		"權杖失效":       {graphFail(401, 190), true},
		"位址被擋":       {transport(egress.ErrBlockedAddress), true},
		"TLS 驗證失敗":   {transport(egress.ErrUpstreamTLS), true},
		"HTTP 500":   {graphFail(500, 0), false},
		"HTTP 503":   {graphFail(503, 2), false},
		"Graph 未知錯誤": {graphFail(400, 1), false},
		"408":        {graphFail(408, 0), false},
		"逾時":         {transport(egress.ErrUpstreamTimeout), false},
		"連線中斷":       {transport(egress.ErrUpstream), false},
		"回應過大":       {transport(egress.ErrTooLarge), false},
		"回應看不懂":      {errFormat, false},
		"其他":         {errors.New("boom"), false},
	} {
		if got := rejected(c.err); got != c.want {
			t.Errorf("%s:rejected = %v", name, got)
		}
	}
}

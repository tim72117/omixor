package server

// webthrottle.go 瀏覽器 session 的敏感寫入(組織憑證的設定、刪除、重新驗證,建立組織,伺服器管理員的寫入,以及模組宣告的憑證寫入與對外發布)的頻率限制:
// 每個使用者每分鐘有上限,同一群組全部使用者合計也有上限。
// 目的:被偷走的 cookie 不能拿來大量試 token(每次設定與重新驗證都會連到平台驗證)、大量對外發布。
// 合計名額只算做得了那件事的人(webauth.go 的 mayUseSharedBudget):沒權限的帳號只受自己的每人上限,耗不掉大家的名額。
// 路由用 WebRoute.Throttle 指定群組名稱(內建三組見 webroutes.go,模組自取名稱);各群組各自一個視窗,互不佔名額。
// 在記憶體裡、固定視窗(1 分鐘);只有通過登入與 CSRF 檢查的請求才會計數(沒登入的請求不能佔名額)。
// omx_ token(CLI)不受這個限制:它不是 cookie 認證,不會走到這裡。

import (
	"math"
	"sync"
	"time"

	"omixor-core/ratelimit"
)

// 預設的每個使用者、群組合計每分鐘上限(var:測試放寬)
var (
	throttlePerUser = 6
	throttleTotal   = 60
)

// groupLimits 個別群組自己的上限 {每人, 合計};沒列的群組用上面的預設。
// server-admin:系統層功能開關是一個一個撥的,預設的每分鐘 6 次不夠
var groupLimits = map[string][2]int{throttleServerAdmin: {30, 90}}

func limitsOf(group string) (per, total int) {
	if l, ok := groupLimits[group]; ok {
		return l[0], l[1]
	}
	return throttlePerUser, throttleTotal
}

type writeThrottle struct {
	now    func() time.Time // 測試換掉
	mu     sync.Mutex
	groups map[string]*ratelimit.Window
}

func newWriteThrottle() *writeThrottle { return &writeThrottle{now: time.Now} }

func (t *writeThrottle) window(group string) *ratelimit.Window {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.groups == nil {
		t.groups = map[string]*ratelimit.Window{}
	}
	w := t.groups[group]
	if w == nil {
		w = &ratelimit.Window{}
		t.groups[group] = w
	}
	return w
}

// allow 這個群組裡這個使用者這一分鐘還有名額就佔一個並回 true。
// shared = false(做不了這件事的人):另外計數,只有每人上限,不佔合計名額
func (t *writeThrottle) allow(group, user string, shared bool) bool {
	per, total := limitsOf(group)
	if !shared {
		group, total = group+"#unauthorized", math.MaxInt
	}
	return t.window(group).Allow(t.now(), user, per, total)
}

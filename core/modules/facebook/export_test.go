package facebook

import (
	"testing"

	"omixor-core/connectflow"
	"omixor-core/egress"
)

// UsePublicURL 測試用:設定對外網址(Meta 登入的回呼網址由它推導;空字串 = 沒設),測試結束還原
func UsePublicURL(t testing.TB, u string) {
	t.Helper()
	connectflow.UsePublicURL(t, u)
}

// UseTestGraph 測試用:把 Graph 的位址換成 base(例如 httptest 伺服器)、對外的 client 換成 doer;測試結束還原。
// 要在建立 API(api.New(...).Handler())之前呼叫,測試不能平行
func UseTestGraph(t testing.TB, base string, doer egress.Doer) {
	t.Helper()
	prev := hooks.Load()
	hooks.Store(&graphHooks{base: base, doer: doer})
	t.Cleanup(func() { hooks.Store(prev) })
}

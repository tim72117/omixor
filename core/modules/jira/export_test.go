package jira

import (
	"net/http"
	"testing"
	"time"
)

// UseTestConfig 端對端測試用:換掉模組的維運設定,並注入假的對外 transport;測試結束還原。
// 要在建立 API(api.New(...).Handler())之前呼叫,測試不能平行
func UseTestConfig(t testing.TB, c Config, rt http.RoundTripper) {
	t.Helper()
	prev := current.Load()
	c.transport = rt
	current.Store(&c)
	t.Cleanup(func() { current.Store(prev) })
}

// SetGateClock 測試用:換掉匯入閘門的時鐘,回傳還原函式的註冊(Cleanup)
func SetGateClock(t testing.TB, now func() time.Time) {
	t.Helper()
	prev := gateNow
	gateNow = now
	t.Cleanup(func() { gateNow = prev })
}

// SetImportTimeout 測試用:縮短一次匯入呼叫的總時限
func SetImportTimeout(t testing.TB, d time.Duration) {
	t.Helper()
	prev := importTimeout
	importTimeout = d
	t.Cleanup(func() { importTimeout = prev })
}

// 讓 jira_test 套件能釘住上限與閘門間隔
const (
	MaxPerCall        = maxPerCall
	GapBetweenImports = gapBetweenImports
)

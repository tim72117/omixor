package voice

import (
	"net/http"
	"testing"

	"omixor-core/egress"
)

// UseTestConfig 端對端測試用:換掉模組的維運設定,並注入假的對外 transport(rt)或建 client 的工廠(mk,驗證 SSRF 守門用真的 transport);
// 測試結束還原。要在建立 API(api.New(...).Handler())之前呼叫,測試不能平行
func UseTestConfig(t testing.TB, c Config, rt http.RoundTripper, mk func(egress.Options) (*http.Client, error)) {
	t.Helper()
	prev := current.Load()
	c.transport, c.newClient = rt, mk
	current.Store(&c)
	t.Cleanup(func() { current.Store(prev) })
}

// 單元測試用:公開內部的檢查函式
func ParseAllowedHosts(s string) ([]string, error)    { return parseAllowedHosts(s) }
func ValidPath(p string) bool                         { return validPath(p) }
func ValidAudioURL(u string) bool                     { return validAudioURL(u) }
func UnifiedDiff(before, after string) (string, bool) { return unifiedDiff(before, after) }
func KindsOf(caps []string) []string                  { return kindsOf(caps) }
func MigrationSQL() string                            { return migrationJobs }

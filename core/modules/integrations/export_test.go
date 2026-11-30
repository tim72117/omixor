package integrations

import (
	"net/http"
	"testing"
)

// UseTestConfig 端對端測試用:換掉模組的維運設定,並注入假的對外 transport 與假的 metadata 伺服器網址;測試結束還原。
// 要在建立 API(api.New(...).Handler())之前呼叫,測試不能平行
func UseTestConfig(t testing.TB, c Config, rt http.RoundTripper, metadataBase string) {
	t.Helper()
	prev := current.Load()
	c.transport, c.metadataBase = rt, metadataBase
	current.Store(&c)
	t.Cleanup(func() { current.Store(prev) })
}

// ---- 端對端測試用的假 Google(重用 gcp_fake_test.go 的 fakeGoogle) ----

// FakeGoogle 假的 Google:token 端點、metadata、Cloud Run、Logging、Monitoring 都在同一個 httptest 伺服器
type FakeGoogle struct{ g *fakeGoogle }

const (
	FakeADCToken = adcToken
	FakeSAToken  = saToken
	FakeSAEmail  = saEmail
)

func NewFakeGoogle(t *testing.T) FakeGoogle { return FakeGoogle{newFakeGoogle(t)} }

// URL 伺服器網址(也當作 metadata 伺服器網址)
func (f FakeGoogle) URL() string { return f.g.srv.URL }

// Hits 某個路徑被打了幾次
func (f FakeGoogle) Hits(path string) int { return f.g.hit(path) }

// SAJSON 測試用服務帳戶金鑰檔(私鑰是測試用的)
func (f FakeGoogle) SAJSON(t *testing.T) string { return gcpTestSAJSON(t, "") }

// Set 蓋掉某個路徑的回應
func (f FakeGoogle) Set(path string, h func(http.ResponseWriter, *http.Request)) { f.g.set(path, h) }

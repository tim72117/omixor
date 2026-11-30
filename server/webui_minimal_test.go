//go:build omixor_minimal

package server

import (
	"strings"
	"testing"

	"omixor-core/module"
)

// 最小組合(go test -tags omixor_minimal -run TestWebMinimal ./...):這個測試執行檔沒編進 integrations,
// 網頁白名單只有核心內建、畫面能力沒有 integrations 的項目。其他測試(憑證、整合的路由)需要預設發行組合,不在這個組合下跑
func TestWebMinimal(t *testing.T) {
	if len(module.All()) != 0 || len(module.WebRoutes()) != 0 {
		t.Fatalf("最小組合不該有任何模組:%v", module.All())
	}
	for pat := range newWebRouteSet() {
		if strings.Contains(pat, "/integrations/github") || strings.Contains(pat, "/integrations/gitlab") || strings.Contains(pat, "/integrations/gcp") {
			t.Fatalf("沒編進 integrations,白名單不能有 %s", pat)
		}
	}
	if _, ok := newWebRouteSet()["POST /api/orgs/{org}/integrations/credentials/{kind}"]; !ok {
		t.Fatal("憑證是核心路由,最小組合也在內建白名單")
	}
	b := mustJSON(webCapabilities(false))
	const want = `{"devTabs":["board","issues","decisions"],"sections":["development","activity","cabinet","channels","incidents","automation","settings"],` +
		`"tabs":{"automation":["agents","dispatch","help","log","chain"],"incidents":["list","stats"],"settings":["members","orgs","features","integrations"]}}`
	if b != want {
		t.Fatalf("最小組合的能力清單:\n%s", b)
	}
}

// skipIfMinimal 最小組合沒編進 integrations 等模組:要靠預設發行組合才成立的測試跳過(最小組合的行為由 TestWebMinimal 等 Minimal 測試驗)
func skipIfMinimal(t testing.TB) {
	t.Helper()
	t.Skip("需要預設發行組合(最小組合沒編進模組)")
}

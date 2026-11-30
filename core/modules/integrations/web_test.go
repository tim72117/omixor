package integrations

import (
	"strings"
	"testing"

	"omixor-core/module"
)

// 模組的網頁宣告:不含憑證路由(核心的路由,由 server 內建清單開放)、讀寫分類符合方法、有宣告的畫面能力
func TestWebSurface(t *testing.T) {
	ws := webSurface()
	if len(ws.Routes) != 6+17+3 { // 3 = 瀏覽器授權(狀態、開始、完成)
		t.Fatalf("路由數 %d", len(ws.Routes))
	}
	for _, r := range ws.Routes {
		if strings.Contains(r.Pattern, "credentials") {
			t.Fatalf("憑證路由不在模組宣告:%s", r.Pattern)
		}
		isGet := strings.HasPrefix(r.Pattern, "GET ")
		want := module.WebWrite
		if strings.Contains(r.Pattern, "/connect/") { // 瀏覽器授權的開始與完成是憑證寫入,要限流
			if want = module.WebCredentialWrite; !isGet && r.Throttle != connectThrottle {
				t.Fatalf("%s 要限流", r.Pattern)
			}
		}
		if isGet != (r.Kind == module.WebRead) || (!isGet && r.Kind != want) {
			t.Fatalf("%s 的 Kind 不對:%v", r.Pattern, r.Kind)
		}
	}
	if got := ws.Caps.Tabs["infrastructure"]; len(got) != 1 || got[0] != "gcp" {
		t.Fatalf("infrastructure 分頁:%v", got)
	}
}

package server

import "testing"

// 瀏覽器 session:讀得到動態與即時更新的路由,寫動態不開(只有 MCP 的 activity_post 與自己的 omx_ token)
func TestWebActivityRoutes(t *testing.T) {
	set := newWebRouteSet()
	for _, pat := range []string{"GET /api/orgs/{org}/activity", "GET /api/orgs/{org}/events"} {
		if _, ok := set[pat]; !ok {
			t.Fatalf("瀏覽器要能用 %s", pat)
		}
	}
	if _, ok := set["POST /api/orgs/{org}/activity"]; ok {
		t.Fatal("瀏覽器不能寫動態")
	}
}

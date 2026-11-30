package visitors

import "omixor-core/module"

// web.go 這個模組開放給瀏覽器(網頁登入的 cookie session)的路由與畫面能力。
// server 的網頁層預設拒絕,只開放核心內建清單與各模組在這裡宣告的路由(core/module/web.go);模組沒編進去,這些路由就是 403、畫面也沒有對應的分頁。
//
// 不含憑證的路由(設定、刪除、重新驗證、讀狀態):那是核心的路由(orgcreds),由 server 的內建清單開放並限每人頻率。

// webSurface 讀:設定與統計;寫:設定(組織管理員才能做,核心判斷)。畫面能力:監控 › 網站訪客
func webSurface() *module.WebSurface {
	const base = "/api/orgs/{org}/integrations/visitors/"
	return &module.WebSurface{
		Routes: []module.WebRoute{
			{Pattern: "GET " + base + "settings", Kind: module.WebRead},
			{Pattern: "GET " + base + "overview", Kind: module.WebRead},
			{Pattern: "POST " + base + "settings", Kind: module.WebWrite},
		},
		Caps: module.WebCaps{Sections: []string{"monitoring"}, Tabs: map[string][]string{"monitoring": {"visitors"}}},
	}
}

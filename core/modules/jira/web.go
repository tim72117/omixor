package jira

import "omixor-core/module"

// web.go 這個模組開放給瀏覽器(網頁登入的 cookie session)的路由與畫面能力。
// server 的網頁層預設拒絕,只開放核心內建清單與各模組在這裡宣告的路由(core/module/web.go);模組沒編進去,這些路由就是 403、畫面也沒有對應的分頁。
//
// 不含憑證的路由(設定、刪除、重新驗證):那是核心的路由,由 server 的內建清單開放並限每人頻率。
// 路由樣式不能含 token、claim、pair 等字樣(module.checkWeb 會擋),所以這裡全是 settings、projects、import。

// webSurface 網頁路由:讀 = 設定與專案清單;寫 = 設定與匯入(都是組織管理員,核心判斷;匯入另有每個組織的閘門)。
// 畫面能力:開發進度 › Jira
func webSurface() *module.WebSurface {
	return &module.WebSurface{
		Routes: []module.WebRoute{
			{Pattern: "GET " + jiraBase + "/settings", Kind: module.WebRead},
			{Pattern: "GET " + jiraBase + "/projects", Kind: module.WebRead},
			{Pattern: "POST " + jiraBase + "/settings", Kind: module.WebWrite},
			{Pattern: "POST " + jiraBase + "/import", Kind: module.WebWrite},
		},
		Caps: module.WebCaps{Tabs: map[string][]string{"development": {"jira"}}},
	}
}

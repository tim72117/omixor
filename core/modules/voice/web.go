package voice

import "omixor-core/module"

// web.go 這個模組開放給瀏覽器(網頁登入的 cookie session)的路由與畫面能力。
// server 的網頁層預設拒絕,只開放核心內建清單與各模組在這裡宣告的路由(core/module/web.go);模組沒編進去,這些路由就是 403、畫面也沒有對應的分頁。
//
// 不開放的:代理路由(agent/…:只給本機程式用的 omx_ token,瀏覽器碰不到)、憑證路由(設定、刪除、重新驗證、讀狀態:那是核心的路由,由 server 內建清單開放並限每人頻率)。
// 發佈是 WebPublish:server 要求組織管理員、body 帶 confirm: true、群組限頻 voice-publish、稽核 web.publish。

// throttlePublish 發佈的限頻群組
const throttlePublish = "voice-publish"

func webSurface() *module.WebSurface {
	const base = "/api/orgs/{org}/integrations/voice/"
	return &module.WebSurface{
		Routes: []module.WebRoute{
			{Pattern: "GET " + base + "settings", Kind: module.WebRead},
			{Pattern: "GET " + base + "jobs", Kind: module.WebRead},
			{Pattern: "GET " + base + "jobs/{id}", Kind: module.WebRead},
			{Pattern: "POST " + base + "settings", Kind: module.WebWrite},
			{Pattern: "POST " + base + "jobs", Kind: module.WebWrite},
			{Pattern: "POST " + base + "jobs/{id}/cancel", Kind: module.WebWrite},
			{Pattern: "POST " + base + "jobs/{id}/retry", Kind: module.WebWrite},
			{Pattern: "POST " + base + "jobs/{id}/discard", Kind: module.WebWrite},
			{Pattern: "POST " + base + "jobs/{id}/publish", Kind: module.WebPublish, Throttle: throttlePublish},
		},
		Caps: module.WebCaps{Sections: []string{"pipelines"}, Tabs: map[string][]string{"pipelines": {"voice"}}},
	}
}

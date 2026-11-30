package facebook

import "omixor-core/module"

// web.go 這個模組開放給瀏覽器(網頁登入的 cookie session)的路由與畫面能力。
// server 的網頁層預設拒絕,只開放核心內建清單與各模組在這裡宣告的路由(core/module/web.go);模組沒編進去,這些路由就是 403、畫面也沒有對應的分頁。
//
// 不含憑證的路由(設定、刪除、重新驗證):那是核心的路由(orgcreds),由 server 的內建清單開放並限每人頻率。
// Meta 登入(login.go)的開始與完成是憑證寫入(限流群組 facebook-connect);回呼不用登入,不在這個清單。
// 發佈與取消排程宣告成 WebPublish:網頁層要求 body 帶 confirm: true、限流(群組 facebook-publish)並寫稽核 web.publish;
// 組織管理員的權限由這個模組的 service 判斷。

// publishThrottle 發佈與取消排程共用的限流群組(同一個人在一個視窗內的總次數)
const publishThrottle = "facebook-publish"

// connectThrottle Meta 登入的開始與完成共用的限流群組
const connectThrottle = "facebook-connect"

// webSurface 讀:設定、專頁、貼文、成效、排程、草稿;寫:設定(組織管理員)、存與刪草稿(成員);發佈:發佈與取消排程(組織管理員)。
// 畫面能力:AI 自動化 › 粉絲專頁(AI 自動化頁面是核心內建的,只需要宣告分頁)
func webSurface() *module.WebSurface {
	r := func(method, path string, kind module.WebKind) module.WebRoute {
		return module.WebRoute{Pattern: method + " " + base + path, Kind: kind}
	}
	pub := func(path string) module.WebRoute {
		return module.WebRoute{Pattern: "POST " + base + path, Kind: module.WebPublish, Throttle: publishThrottle}
	}
	cred := func(path string) module.WebRoute {
		return module.WebRoute{Pattern: "POST " + base + path, Kind: module.WebCredentialWrite, Throttle: connectThrottle}
	}
	return &module.WebSurface{
		Routes: []module.WebRoute{
			r("GET", "settings", module.WebRead),
			r("GET", "pages", module.WebRead),
			r("GET", "posts", module.WebRead),
			r("GET", "insights", module.WebRead),
			r("GET", "scheduled", module.WebRead),
			r("GET", "drafts", module.WebRead),
			r("GET", "drafts/{id}", module.WebRead),
			r("POST", "settings", module.WebWrite),
			r("POST", "drafts", module.WebWrite),
			r("POST", "drafts/{id}/delete", module.WebWrite),
			pub("drafts/{id}/publish"),
			pub("drafts/{id}/resolve"),
			pub("scheduled/{id}/cancel"),
			r("GET", "connect", module.WebRead),
			cred("connect"),
			cred("connect/finish"),
		},
		Caps: module.WebCaps{Tabs: map[string][]string{"automation": {"facebook"}}},
	}
}

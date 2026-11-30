package office

import "omixor-core/module"

// web.go 開放給瀏覽器(網頁登入的 cookie session)的路由。
//
// 檢視器(/office 的 3D 頁面)是另一個瀏覽器頁面:它自己載入的檔案、連 SSE、回報狀態都用同一個 cookie,所以這四條要開放。
// 不開放 command:網頁不下命令(命令只有 omx token 的 CLI、MCP 工具)。沒有新增畫面的區段或分頁:畫面只在標題列放一個連結(web/src/modules/office)。
//
// 回報(POST report)是 WebWrite:要 CSRF 標頭與同源(檢視器的 bridge.js 有帶);不是憑證也不是對外發布,所以不需要 Throttle
// (檢視器每 0.3 秒最多回報一次狀態,限頻會誤傷)。每個組織同時最多 8 個檢視器連線(Hub 的上限)。
func webSurface() *module.WebSurface {
	return &module.WebSurface{Routes: []module.WebRoute{
		{Pattern: "GET " + base + "/state", Kind: module.WebRead},
		{Pattern: "GET " + base + "/events", Kind: module.WebRead},
		{Pattern: "GET " + base + "/files/{path...}", Kind: module.WebRead},
		{Pattern: "POST " + base + "/report", Kind: module.WebWrite},
	}}
}

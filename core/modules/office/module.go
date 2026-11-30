// Package office 是選用模組「辦公室」:3D 虛擬辦公室(repo 的 office3d/)的後端橋接。只能在單一行程運作(SingleProcess),
// 只有本機發行組合(omixor-local)編進去,雲端伺服器不掛載(module.RejectSingleProcess)。
//
// 內容:
//
//	hub.go       一個組織一個 Hub:命令(驗證、狀態機)、檢視器連線(SSE 訊息、主檢視器)、檢視器回報、狀態查詢(記憶體內)
//	registry.go  組織 → Hub(第一次用到才建;路由與工具共用);組織之間完全隔離
//	parse.go     命令解析(text → 動作;和 office3d/viewer/js/command.js 同一套規則)
//	catalog.go   角色與地點(office3d/places.json)與資料夾的搜尋
//	static.go    檢視器與 glb 模型的靜態檔(白名單、os.Root)
//	routes.go    /api/orgs/{org}/office/{state,command,events,report,files/...}
//	tools.go     MCP 工具 office_move、office_state
//	web.go       開放給網頁登入(cookie)的路由:檢視器要用的 state、events、report、files
//	vars.go      維運設定 OMIXOR_OFFICE_DIR
//
// 設計重點:
//   - 辦公室的「角色」是 office3d 模型裡固定的那幾個人物(places.json 的 agents),不是組織的虛擬角色(agents);
//     組織的角色資料不會被讀取或推進來(舊 console 也是這樣),所以這個模組不依賴 agents、任務等核心資料。
//   - 狀態只在記憶體:每個組織一個 Hub,行程重開就清掉。權限一律由核心判斷:每條路由與工具都要是該組織成員。
//   - 檢視器是 /console 開出來的另一個瀏覽器頁面,用同一個網頁登入 cookie 打 API(不另設「本機使用者」);
//     命令只有 omx token(MCP、CLI)能下,網頁沒有開放命令路由。
//   - 沒有 OMIXOR_OFFICE_DIR / office3d 資料夾時模組照常載入:state 回 available=false、命令 503、檔案 404,畫面藏起入口。
//
// 取代的舊 console 檔案(只存在 git 歷史,可用 git log / git show 取得):console/internal/office/、console/internal/web/office.go、console/internal/mcp/tools_office.go
//
// 憑證種類:無
//
// 加上與拆除:
//
//	加上:入口程式的 modules.go 加一行 `_ "omixor-core/modules/office"`(發行組合見 server/cmd/*/modules.go;只能加在本機的)
//	拆除:刪掉那一行 import、`core/modules/office/` 與 `web/src/modules/office/`;重編即可(沒有資料庫資料要清)。
package office

import (
	"omixor-core/module"
)

// ModuleID 模組代號
const ModuleID = "office"

func init() {
	module.Register(module.Module{
		ID:            ModuleID,
		Name:          "辦公室",
		Description:   "3D virtual office: per-organization agent positions and move commands for the office viewer (local single-process only).",
		Configure:     configure,
		Routes:        routes,
		Tools:         tools(),
		Web:           webSurface(),
		SingleProcess: true,
	})
}

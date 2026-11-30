// Package visitors 是選用模組「網站訪客」:讀網站後台的會員與訪客統計,用組織設定的網址與管理員 token(組織憑證),
// 提供畫面分頁(監控 › 網站訪客)與 MCP 工具 site_visitors。
//
// 取代的舊 console 檔案(只存在 git 歷史,可用 git log / git show 取得):console/internal/core/visitors.go、console/internal/mcp/tools_visitors.go 與相關畫面接線
//
// 憑證種類:visitors(登記在 core/orgcreds,方法 bearer = 網站後台的管理員 API token;設定憑證前要先設網址,存之前會向網站驗證一次)
//
// 內容:
//
//	module.go    註冊(功能、API 路由、MCP 工具、網頁介面)
//	vars.go      維運設定的環境變數(OMIXOR_VISITORS_ALLOWED_HOSTS、OMIXOR_VISITORS_CA_FILE)
//	config.go    維運設定(啟動時 Configure 檢查)與對外連線 client
//	settings.go  組織設定(網址、顯示名稱;存在 OrgDoc,kind = visitors)
//	kinds.go     憑證種類與驗證
//	client.go    對網站後台 API 的呼叫與錯誤
//	reader.go    讀取器:快取、重新整理節流、限流與出錯時回舊資料(REST 與 MCP 共用;快取與節流零件用 core/snapcache)
//	model.go     統計的資料格式與寬鬆解碼
//	routes.go    REST 路由;web.go 開放給瀏覽器的路由與畫面能力;tools.go MCP 工具
//
// 加上與拆除:
//
//	加上:入口程式的 modules.go 加一行 `_ "omixor-core/modules/visitors"`(發行組合見 server/cmd/*/modules.go)
//	拆除:刪掉那一行 import、`core/modules/visitors/` 與 `web/src/modules/visitors/`;重編即可。
//	      資料與憑證留在資料庫,不會被動到;要清掉:omixor-server modules purge visitors --confirm
//	      (組織存著的功能開關值保留但不生效,見 core/model/features.go)
package visitors

import (
	"omixor-core/model"
	"omixor-core/module"
)

// ModuleID 模組代號
const ModuleID = "visitors"

// Features 模組擁有的功能(從 core/model/features.go 搬來,key、預設值不變):組織層預設關(需要另外設定網站連線)
var Features = []model.Feature{
	{Key: "monitoring.visitors", Parent: "monitoring", Name: "網站訪客", Description: "網站的會員與訪客統計(透過連線讀取;需另外設定網站連線)", Default: false},
}

func init() {
	module.Register(module.Module{
		ID:            ModuleID,
		Name:          "網站訪客",
		Description:   "Website visitors and members statistics, read from the website's admin API with an organization credential.",
		Features:      Features,
		Configure:     configure,
		Routes:        routes,
		Tools:         moduleTools(),
		Web:           webSurface(),
		ImportConsole: importConsole,
	})
}

// Package jira 是選用模組「Jira」:把 Jira 專案的 Issue(含留言與圖片附件)匯入組織的 Issue(只讀 Jira,不會改 Jira 上的東西)。
//
// 用法:入口程式 `import _ "omixor-core/modules/jira"` 才會編進去(見 core/module);沒 import 時
// /api/orgs/{org}/integrations/jira/* 不存在(404)、MCP 沒有 jira_* 工具、功能清單沒有 development.jira(開發進度不顯示 Jira 分頁)。
//
// 取代舊 console 的 Jira 匯入(console/internal/core/jira.go、jira_attachments.go;只存在 git 歷史)。內容:
//
//	module.go    註冊(功能、API 路由、工具、網頁能力)
//	settings.go  組織的 Jira 設定(網址、email;存在核心 store 的通用組織設定文件 kind = jira)與網址正規化
//	kinds.go     憑證種類 jira(basic = email:API token、pat = 個人存取權杖;驗證 = GET /rest/api/2/myself)
//	client.go    Jira REST 呼叫層(core/egress:SSRF 防護、同主機轉址;錯誤不含憑證)
//	search.go    專案清單、搜尋(Cloud 的 search/jql 與 Server/DC 的 search)、留言、分頁游標
//	convert.go   Jira Issue → service.ExternalIssue(連結、狀態、優先度、標籤、作者、留言 id)
//	attach.go    同主機圖片附件下載 → Service.ImportAttachment,內文圖片換成 /api/attachments/<id>
//	import.go    匯入流程(上限、時限、每組織閘門),寫入一律走 Service.ImportExternalIssues
//	routes.go、web.go、tools.go  REST 路由、瀏覽器白名單、MCP 工具(jira_projects、jira_import)
//	config.go、vars.go           維運設定(OMIXOR_JIRA_ALLOWED_HOSTS、OMIXOR_JIRA_CA_FILE)
//
// 取代的舊 console 檔案(只存在 git 歷史,可用 git log / git show 取得):console/internal/core/jira.go、jira_attachments.go
//
// 憑證種類:jira(登記在 core/orgcreds,本模組的 kinds.go)
//
// 加上與拆除:
//
//	加上:入口程式的 modules.go 加一行 `_ "omixor-core/modules/jira"`(發行組合見 server/cmd/*/modules.go)
//	拆除:刪掉那一行 import、`core/modules/jira/` 與 `web/src/modules/jira/`;重編即可。
//	      資料與憑證留在資料庫,不會被動到(匯入的 Issue 是一般 Issue);要清掉:omixor-server modules purge jira --confirm
//	      (組織存著的功能開關值保留但不生效,見 core/model/features.go)
package jira

import (
	"omixor-core/model"
	"omixor-core/module"
)

// ModuleID 模組代號
const ModuleID = "jira"

// Features 模組擁有的功能(登記到 model.Features)。
//
// development.jira:開發進度 › Jira,把 Jira 專案匯入組織的 Issue(組織管理員;只讀 Jira)
var Features = []model.Feature{
	{Key: featureJira, Parent: "development", Name: "Jira 匯入", Description: "把 Jira 專案的 Issue(含留言與圖片)匯入組織的 Issue(組織管理員;只讀 Jira)", Default: true},
}

func init() {
	module.Register(module.Module{
		ID:          ModuleID,
		Name:        "Jira",
		Description: "Import Jira projects' issues (with comments and image attachments) into the organization's issues; read-only on Jira",
		Features:    Features,
		Configure:   configure,
		Routes:      routes,
		Tools:       moduleTools(),
		Web:         webSurface(),
	})
}

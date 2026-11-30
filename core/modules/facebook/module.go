// Package facebook 是選用模組「粉絲專頁」:讀 Facebook 粉絲專頁的貼文、成效與排程貼文,管理貼文草稿;
// 發佈與排程只有「組織管理員在畫面上按」(網頁登入)能做(Graph 的 scheduled_publish_time 由 Facebook 執行),AI 完全沒有發佈或排程的路。
// 提供畫面分頁(AI 自動化 › 粉絲專頁)與 MCP 工具 fb_pages、fb_posts、fb_insights、fb_drafts、fb_draft_save。
//
// 取代的舊 console 檔案(只存在 git 歷史,可用 git log / git show 取得):console/internal/core/facebook*.go、console/internal/mcp/tools_facebook.go 與相關畫面接線
//
// 憑證種類:facebook(登記在 core/orgcreds,方法 page_tokens = JSON {"pages":[{"id":"…","token":"…"}]},最多 50 個專頁;
// 存之前逐一向 Graph 驗證,任何一個被拒就整份不存);facebook_app(app_secret = JSON {"appId","appSecret"},Meta 登入用)。
// 專頁權杖可以直接貼上,或用「使用 Meta 登入」取得(login.go,含 Meta 應用程式要做的設定)
//
// 內容:
//
//	module.go    註冊(功能、資料表遷移、API 路由、MCP 工具、網頁介面)
//	kinds.go     憑證種類 facebook 與驗證
//	appcred.go   憑證種類 facebook_app(Meta 應用程式)
//	login*.go    使用 Meta 登入:流程(login.go)、路由(login_routes.go);state、cookie、進行中的交易在 core/connectflow
//	graph.go     對 Graph API 的呼叫層(主機固定 graph.facebook.com,權杖只放 Authorization 標頭)與錯誤
//	model.go     Graph 資料的寬鬆解碼與輸出格式、成效指標白名單
//	settings.go  組織設定(Graph 版本、要管理的專頁清單;存在 OrgDoc,kind = facebook)
//	reader.go    讀取器:快取、重新整理節流、限流與出錯時回舊資料(REST 與 MCP 共用;零件用 core/snapcache)
//	insights.go  專頁與貼文成效(指標候選、被淘汰的指標逐一問)
//	drafts.go    草稿(資料表 omixor_facebook_drafts)的存取與權限
//	publish.go   發佈、排程、取消排程(只有網頁登入的組織管理員 + confirm,見該檔檔頭)
//	publish_state.go  發佈中與結果不明的狀態(佔住草稿、判斷 Facebook 的回應、人工確認)
//	routes.go    REST 路由;web.go 開放給瀏覽器的路由與畫面能力;tools.go MCP 工具
//
// 安全邊界:發佈、排程、取消排程只收網頁登入的組織管理員且 body 要 confirm:true(omx_ token 就算是管理員也 403:代理用的就是它),
// MCP 沒有任何發佈、排程、取消排程的工具;fb_draft_save 只存草稿,而且不標唯讀,所以 OAuth 唯讀授權、
// 角色端點都看不到也呼叫不到,只有 omx_ 使用者 token 能存草稿。
//
// 加上與拆除:
//
//	加上:入口程式的 modules.go 加一行 `_ "omixor-core/modules/facebook"`(發行組合見 server/cmd/*/modules.go)
//	拆除:刪掉那一行 import、`core/modules/facebook/` 與 `web/src/modules/facebook/`;重編即可。
//	      資料(草稿表)與憑證留在資料庫,不會被動到;要清掉:omixor-server modules purge facebook --confirm
//	      (組織存著的功能開關值保留但不生效,見 core/model/features.go)
package facebook

import (
	"omixor-core/connectflow"
	"omixor-core/model"
	"omixor-core/module"
)

// ModuleID 模組代號
const ModuleID = "facebook"

// FeatureKey 模組擁有的功能 key(MCP 工具與畫面分頁共用)
const FeatureKey = "automation.facebook"

// Features 模組擁有的功能(從 core/model/features.go 搬來,key、預設值不變)。
// 注意:搬出核心後,登記順序在 AI 自動化分頁的最後(以前在「自動執行」之後)
var Features = []model.Feature{
	{Key: FeatureKey, Parent: "automation", Name: "粉絲專頁", Description: "Facebook 粉絲專頁的草稿、發文與成效", Default: true},
}

// draftsTable 草稿表。id 由程式產生 UUID(不依賴資料庫的擴充);scheduled_at 在草稿階段是「建議發佈時間」,排程後是 Facebook 要發佈的時間。
// state 的值:draft、publishing、unconfirmed、scheduled、published,failed 保留(目前發佈失敗時草稿回到 draft、錯誤寫在 error)
const draftsTable = "omixor_facebook_drafts"

// migrations 草稿表與之後加的欄位。版本只能往後加,不能改已出去的 SQL
func migrations() []module.Migration {
	return []module.Migration{{
		Version: 1, Name: "drafts", Tables: []string{draftsTable},
		SQL: `create table if not exists omixor_facebook_drafts (
	id uuid primary key,
	org text not null references omixor_orgs (id) on delete cascade,
	page_id text not null default '',
	text text not null default '',
	link text not null default '',
	image_attachment text not null default '',
	source text not null default '',
	state text not null default 'draft',
	scheduled_at timestamptz,
	graph_post_id text not null default '',
	error text not null default '',
	created_by text not null default '',
	created_at timestamptz not null,
	updated_at timestamptz not null,
	published_by text not null default '',
	published_at timestamptz
);
create index if not exists omixor_facebook_drafts_org_state_idx on omixor_facebook_drafts (org, state);`,
	}, {
		Version: 2, Name: "draft_version",
		SQL: `alter table omixor_facebook_drafts add column if not exists version bigint not null default 1;`,
	}, {
		// 發佈中與結果不明時要記得這次是「排程到何時」(null = 立刻發佈),人工確認時才不會把排程的當成已發佈
		Version: 3, Name: "draft_publish_at",
		SQL: `alter table omixor_facebook_drafts add column if not exists publish_at timestamptz;`,
	}}
}

func init() {
	module.Register(module.Module{
		ID:            ModuleID,
		Name:          "粉絲專頁",
		Description:   "Facebook Pages posts, insights and drafts. Only an organization admin in the web UI can publish or schedule; there is no publish tool for AI.",
		Features:      Features,
		Migrations:    migrations(),
		Configure:     connectflow.Configure,
		ImportConsole: importConsole,
		Routes:        routes,
		Tools:         moduleTools(),
		Web:           webSurface(),
	})
}

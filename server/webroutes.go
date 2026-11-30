package server

// webroutes.go 瀏覽器 session 的路由白名單與畫面能力清單的組成(規則與限制見 webauth.go 檔頭)。
//
// 白名單 = 核心內建的路由(builtinWebRoutes:核心 API,包含整合憑證的路由)+ 各模組宣告的路由(module.WebRoutes());
// 能力清單 = 核心內建的畫面 + 各模組宣告的能力(module.WebCapabilities())。
// 模組在 init() 註冊,所以兩者都在建立 handler 時才組(不在 package 初始化時);不在其中的路由一律 403(預設拒絕)。

import (
	"fmt"
	"strings"

	"omixor-core/module"
)

// 限頻群組名稱(webthrottle.go):各群組各自計數、各自上限,互不佔名額
const (
	throttleCredentialWrite = "credential-write" // 組織整合憑證的設定、刪除、重新驗證
	throttleOrgCreate       = "org-create"       // 建立組織
	throttleServerAdmin     = "server-admin"     // 伺服器管理員的寫入(停用使用者、撤銷授權、系統層功能開關)
)

// orgCreatePattern 建立組織:瀏覽器 session 保留伺服器管理員身分的路由之一(另一組是 serverAdminPatterns;其他路由一律降級;核心仍判斷是不是伺服器管理員)
const orgCreatePattern = "POST /api/orgs"

// serverAdminPatterns 伺服器管理員專用的核心路由:瀏覽器 session 只放行伺服器管理員(其他人 403,不看核心是否讓一般使用者讀),
// 放行時和建立組織一樣保留真正的角色(核心照樣判斷)。POST 另外限頻;稽核在核心。
// 加路由前確認回應不含任何憑證、也不能用來提升權限(所以沒有 POST /api/admin/users、/api/admin/tokens)
var serverAdminPatterns = []string{
	"GET /api/admin/audit",
	"GET /api/admin/users", "POST /api/admin/users/disable", "POST /api/admin/users/oauth-revoke",
	"GET /api/system/features", "POST /api/system/features",
	// 登入方式的唯讀狀態(不含密碼、金鑰)與 LDAP 連線測試(不收任何輸入,只測目前生效的那一台)
	"GET /api/admin/auth", "POST /api/admin/auth/test",
	// LDAP 登入設定的讀取、儲存、測試登入。例外於上面的原則:能改登入方式就能決定誰登入得進來,所以核心另外要求
	// 只能是瀏覽器登入的伺服器管理員、啟用要用管理員帳號試登入成功、密碼只寫不讀(core/service/ldap_settings*.go)
	"GET /api/admin/auth/ldap", "POST /api/admin/auth/ldap", "POST /api/admin/auth/ldap/test",
}

// credentialWritePatterns 組織整合憑證的寫入、刪除、重新驗證(組織管理員,核心判斷;write-only:回應只有狀態)。
// 屬於核心路由,所以在內建清單,不是哪個模組宣告的
var credentialWritePatterns = func() []string {
	const base = "POST /api/orgs/{org}/integrations/credentials/{kind}"
	return []string{base, base + "/delete", base + "/test"}
}()

// builtinWebRoutes 核心 API 開放給瀏覽器 session 的路由(core/api 比對到的樣式)。畫面要用新的核心路由時才加;加之前確認不會發出憑證或做伺服器管理。
// 模組自己的路由由模組宣告(Module.Web),不要加在這裡。GET 都是 WebRead、POST 與 PUT 都是 WebWrite,另外兩種特別標
func builtinWebRoutes() []module.WebRoute {
	const org = "/api/orgs/{org}"
	const issue = org + "/issues/{id}"
	const item = issue + "/items/{itemId}"
	const dec = org + "/decisions"
	const docs, chn, inc = org + "/docs", org + "/channels", org + "/incidents"
	var routes []module.WebRoute
	for _, p := range []string{
		"GET /api/auth/me", "GET /api/orgs",
		// 編進這台的選用模組(唯讀:id、名稱、說明、功能 key,沒有設定與機密)。畫面靠它決定模組的分頁顯不顯示
		"GET /api/modules",
		"GET " + org + "/actors", "GET " + org + "/system", "GET " + org + "/projects", "GET " + org + "/agents",
		// 組織成員(讀:成員;新增、改角色、移除:組織管理員,核心判斷;還不是伺服器使用者的 email 只有伺服器管理員能建,瀏覽器裡當一般成員,所以建不了)
		// 與組織層的功能開關(寫:組織管理員,核心判斷;系統層的在 serverAdminPatterns)。
		// 組織:改外觀(組織管理員,核心判斷)、建立(不降級,見 admitBrowser;核心限伺服器管理員)。不含刪除(只能用 CLI 的 omx_ token)
		"PUT " + org, orgCreatePattern,
		"GET " + org + "/members", "POST " + org + "/members", "POST " + org + "/members/remove", "POST " + org + "/system",
		// Issue 與看板
		"GET " + org + "/issues", "GET " + org + "/issues/board", "POST " + org + "/issues", "GET " + issue, "POST " + issue,
		"POST " + issue + "/comments", "POST " + issue + "/accept", "POST " + issue + "/release",
		"POST " + issue + "/delete", "POST " + issue + "/restore", "POST " + issue + "/purge",
		"POST " + org + "/attachments",
		// 圖表渲染(線框圖、流程圖;POST 但只是純渲染、不存資料;成員,核心判斷;內容、時間、同時數的上限在核心 diagram.go)
		"POST " + org + "/diagram/render",
		// 子項
		"GET " + issue + "/items", "POST " + item + "/claim", "POST " + item + "/report", "POST " + item + "/cancel",
		// 待決定
		"GET " + dec, "POST " + dec, "POST " + dec + "/{id}/answer", "POST " + dec + "/{id}/withdraw",
		"POST " + dec + "/{id}/reopen", "POST " + dec + "/{id}/to-issue",
		// 文件櫃:讀結構與文件、寫文件、改結構 layout(組織管理員,核心判斷;不含 import、局部讀寫 read/edit:畫面不用)
		"GET " + org + "/cabinet", "POST " + org + "/cabinet/layout", "POST " + docs, "GET " + docs + "/{id}", "GET " + docs + "/{id}/template", "POST " + docs + "/{id}", "POST " + docs + "/{id}/delete",
		// 訊息頻道(不含 inbox 與單筆 GET:畫面用清單的未讀數)
		"GET " + chn, "POST " + chn, "POST " + chn + "/{id}", "POST " + chn + "/{id}/members",
		"GET " + chn + "/{id}/messages", "POST " + chn + "/{id}/messages", "POST " + chn + "/{id}/read",
		// 專案管理:新增、修改、刪除(組織管理員,核心判斷;不含單筆 GET:畫面不用)
		"POST " + org + "/projects", "PUT " + org + "/projects/{id}", "POST " + org + "/projects/{id}/delete",
		// 專案成員(讀:看得到專案的成員;改:組織管理員或專案管理員)與倉庫連結(組織管理員),都由核心判斷。
		// 連結清單不用另外開:GET …/projects 的每個專案已經帶 repos
		"GET " + org + "/projects/{id}/members", "POST " + org + "/projects/{id}/members", "POST " + org + "/projects/{id}/members/remove",
		"POST " + org + "/projects/{id}/repos", "POST " + org + "/projects/{id}/repos/delete",
		// 組織鏈:讀(成員)、整份取代(組織管理員);不含依鏈委派 agent-tasks/delegate(角色憑證用)
		"GET " + org + "/chain", "POST " + org + "/chain",
		// 虛擬角色與任務:成員讀清單;角色的新增、修改、刪除、立刻排例行任務、取消、退回待領取、回覆、轉移任務要組織管理員(核心判斷);
		// 派任務:管理員派給任何角色,成員要組織鏈上有 user → agent 的邊(核心判斷)。
		// 開始前的預覽(唯讀:任務、相關內容、角色定義與 digest;成員且看得到任務,核心判斷;看不到的段落不附文字):網頁的「開始」要靠它
		// 不含任何會發出角色憑證或領取驗證碼的路由(claim、claim-next、{id}/claim、worker/*、release、report)、agents-import、單筆 GET 與 agents/{id}/tools(畫面不用)
		"POST " + org + "/agents", "POST " + org + "/agents/{id}/delete", "POST " + org + "/agents/{id}/routines/{rid}/run",
		"GET " + org + "/agent-tasks", "GET " + org + "/agent-tasks/{id}/preview", "POST " + org + "/agent-tasks", "POST " + org + "/agent-tasks/transfer",
		"POST " + org + "/agent-tasks/{id}/cancel", "POST " + org + "/agent-tasks/{id}/reply", "POST " + org + "/agent-tasks/{id}/requeue",
		// omixor-runner:看狀態與執行紀錄(可見性由核心判斷)、下指令(暫停、停止:擁有者與組織管理員;恢復、啟動:只有擁有者;只有動作與任務編號,核心判斷)。
		// 不含 sync:那是 runner 用自己的 token 回報
		"GET " + org + "/runners", "GET " + org + "/runner-runs", "GET " + org + "/runners/{runner}/runs/{run}", "POST " + org + "/runners/{runner}/command",
		// runner 的角色設定:擁有者與組織管理員看;只有擁有者能改自動執行、模型、推論強度、逾時(核心判斷,runner 本機再檢查)
		"GET " + org + "/runners/{runner}/settings", "POST " + org + "/runners/{runner}/settings",
		// 事件(不含 import 與單筆 GET:清單已含時間軸)
		"GET " + inc, "POST " + inc, "POST " + inc + "/{id}",
		// 整合憑證的狀態(只有 metadata;核心路由)
		"GET " + org + "/integrations/credentials",
		// 動態牆(只讀;寫動態是 MCP 的 activity_post,瀏覽器不開)與即時更新(SSE,只通知有變更)
		"GET " + org + "/activity", "GET " + org + "/events",
	} {
		r := module.WebRoute{Pattern: p, Kind: module.WebRead}
		if !strings.HasPrefix(p, "GET ") {
			r.Kind = module.WebWrite
		}
		if p == orgCreatePattern {
			r.Throttle = throttleOrgCreate
		}
		routes = append(routes, r)
	}
	// 憑證的寫入、刪除、重新驗證:組織管理員在畫面輸入(write-only:token 送出後讀不回來),每個使用者限頻
	for _, p := range credentialWritePatterns {
		routes = append(routes, module.WebRoute{Pattern: p, Kind: module.WebCredentialWrite, Throttle: throttleCredentialWrite})
	}
	for _, p := range serverAdminPatterns {
		r := module.WebRoute{Pattern: p, Kind: module.WebRead}
		if !strings.HasPrefix(p, "GET ") {
			r.Kind, r.Throttle = module.WebWrite, throttleServerAdmin
		}
		routes = append(routes, r)
	}
	return routes
}

// webRouteSet 路由樣式 → 宣告(只收 core/api 比對到的 r.Pattern,不在其中的一律拒絕)
type webRouteSet map[string]module.WebRoute

// newWebRouteSet 核心內建加上已註冊模組宣告的路由;內建與模組、或模組之間重複是程式錯誤(模組之間的重複已在註冊時擋下)
func newWebRouteSet() webRouteSet {
	set := webRouteSet{}
	for _, r := range append(builtinWebRoutes(), module.WebRoutes()...) {
		if _, dup := set[r.Pattern]; dup {
			panic(fmt.Sprintf("網頁路由 %q 重複(核心內建與模組宣告)", r.Pattern))
		}
		set[r.Pattern] = r
	}
	return set
}

// 畫面的區段與分頁固定的顯示順序;核心內建與模組宣告的項目都依這個順序排(沒列在這裡的排在後面,維持宣告的順序),
// 所以有沒有編進某個模組,其他項目的相對順序不變。"development" 的分頁在回應裡是 devTabs
var webCapOrder = module.WebCaps{
	Sections: []string{"development", "activity", "pipelines", "infrastructure", "monitoring", "cabinet", "channels", "incidents", "automation", "settings", "system"},
	Tabs: map[string][]string{
		"development":    {"board", "issues", "decisions", "repos", "jira"},
		"infrastructure": {"gcp"},
		"settings":       {"repos", "members", "orgs", "features", "integrations", "users", "auth", "audit"},
	},
}

// builtinWebCaps 核心有後端的畫面。事件的值班沒有後端;AI 自動化有虛擬角色、派發(手動排隊)、需要處理、執行日誌(外部 omixor-runner 回報的)、組織鏈(流程、紀錄、成效、待核准沒有);
// 設定有成員、組織(切換、改外觀:組織管理員;建立:伺服器管理員;刪除不開)、功能、整合(只有 MCP 位址)(連線、AI、團隊沒有後端)。其他頁面沒列 = 分頁全有
var builtinWebCaps = module.WebCaps{
	Sections: []string{"development", "activity", "cabinet", "channels", "incidents", "automation", "settings"},
	Tabs: map[string][]string{
		"development": {"board", "issues", "decisions"},
		"incidents":   {"list", "stats"},
		"automation":  {"agents", "dispatch", "help", "log", "chain"},
		"settings":    {"members", "orgs", "features", "integrations"},
	},
}

// serverAdminWebCaps 只給伺服器管理員的畫面(後端是 serverAdminPatterns):系統(系統層功能開關)、設定 › 帳號、認證、稽核紀錄
var serverAdminWebCaps = module.WebCaps{
	Sections: []string{"system"},
	Tabs:     map[string][]string{"settings": {"users", "auth", "audit"}},
}

// webCapabilities 這台伺服器有後端的畫面(畫面照這個隱藏其他頁面與動作;組織的功能開關照舊另外生效):
// 內建 + 已註冊模組宣告的,serverAdmin 再加 serverAdminWebCaps。只決定顯示,能不能呼叫由路由與核心判斷
func webCapabilities(serverAdmin bool) map[string]any {
	sources := []module.WebCaps{builtinWebCaps, module.WebCapabilities()}
	if serverAdmin {
		sources = append(sources, serverAdminWebCaps)
	}
	var sections []string
	tabs := map[string][]string{}
	for _, c := range sources {
		sections = uniqueConcat(sections, c.Sections)
		for sec, list := range c.Tabs {
			tabs[sec] = uniqueConcat(tabs[sec], list)
		}
	}
	for sec, list := range tabs {
		tabs[sec] = inOrder(list, webCapOrder.Tabs[sec])
	}
	dev := tabs["development"]
	delete(tabs, "development")
	return map[string]any{
		"sections": inOrder(sections, webCapOrder.Sections),
		"devTabs":  dev,
		"tabs":     tabs,
	}
}

// uniqueConcat a 加上 b 裡還沒有的項目(不改動 a 的底層陣列)
func uniqueConcat(a, b []string) []string {
	out := append([]string{}, a...)
	have := map[string]bool{}
	for _, s := range a {
		have[s] = true
	}
	for _, s := range b {
		if !have[s] {
			have[s] = true
			out = append(out, s)
		}
	}
	return out
}

// inOrder 依 order 排列 list:order 裡有的先、照 order 的順序,其餘接在後面維持原本順序
func inOrder(list, order []string) []string {
	in := map[string]bool{}
	for _, s := range list {
		in[s] = true
	}
	out := make([]string, 0, len(list))
	for _, s := range order {
		if in[s] {
			out = append(out, s)
			delete(in, s)
		}
	}
	for _, s := range list {
		if in[s] {
			out = append(out, s)
		}
	}
	return out
}

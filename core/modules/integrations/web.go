package integrations

// web.go 這個模組開放給瀏覽器(網頁登入的 cookie session)的路由與畫面能力。
// server 的網頁層預設拒絕,只開放核心內建清單與各模組在這裡宣告的路由(core/module/web.go);模組沒編進去,這些路由就是 403、畫面也沒有對應的分頁。
//
// 不含整合憑證的路由(設定、刪除、重新驗證、讀狀態):那是核心的路由,由 server 的內建清單開放並限每人頻率。

import "omixor-core/module"

// connectThrottle 瀏覽器授權的開始與完成共用的限流群組
const connectThrottle = "integration-connect"

// webSurface 宣告 GitHub、GitLab、GCP 的網頁路由與能力:
//   - 讀:唯讀資料(概況、Actions、Pipeline、PR/MR、Cloud Run、Logging、Monitoring)與組織設定
//   - 寫:組織設定與第一次匯入舊設定(都是組織管理員才能做,核心判斷)
//
// 畫面能力:開發進度 › Repositories、基礎設施(只有 GCP)、設定 › 程式碼倉庫
func webSurface() *module.WebSurface {
	const integ = "/api/orgs/{org}/integrations"
	var routes []module.WebRoute
	add := func(kind module.WebKind, patterns ...string) {
		for _, p := range patterns {
			routes = append(routes, module.WebRoute{Pattern: p, Kind: kind})
		}
	}
	add(module.WebWrite,
		"POST "+integ+"/github/import", "POST "+integ+"/gitlab/import", "POST "+integ+"/gcp/import",
		"POST "+integ+"/github", "POST "+integ+"/gitlab", "POST "+integ+"/gcp/settings")
	add(module.WebRead,
		"GET "+integ+"/github", "GET "+integ+"/gitlab", "GET "+integ+"/gcp/settings",
		"GET "+integ+"/github/overview", "GET "+integ+"/github/runs", "GET "+integ+"/github/runs/{id}/jobs",
		"GET "+integ+"/github/jobs/{id}/log", "GET "+integ+"/github/pull",
		"GET "+integ+"/gitlab/overview", "GET "+integ+"/gitlab/pipelines/{id}/jobs", "GET "+integ+"/gitlab/jobs/{id}/log", "GET "+integ+"/gitlab/mr",
		"GET "+integ+"/gcp/overview", "GET "+integ+"/gcp/revisions", "GET "+integ+"/gcp/executions", "GET "+integ+"/gcp/logs", "GET "+integ+"/gcp/metrics")
	// 瀏覽器授權(oauth_connect.go):開始與完成是憑證寫入;回呼不用登入,不在這個清單
	add(module.WebRead, "GET "+integ+"/connect/{kind}")
	for _, p := range []string{"POST " + integ + "/connect/{kind}", "POST " + integ + "/connect/{kind}/finish"} {
		routes = append(routes, module.WebRoute{Pattern: p, Kind: module.WebCredentialWrite, Throttle: connectThrottle})
	}
	return &module.WebSurface{
		Routes: routes,
		Caps: module.WebCaps{
			Sections: []string{"infrastructure"},
			Tabs:     map[string][]string{"development": {"repos"}, "infrastructure": {"gcp"}, "settings": {"repos"}},
		},
	}
}

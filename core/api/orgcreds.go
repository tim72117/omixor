package api

import (
	"net/http"

	"omixor-core/module"
	"omixor-core/orgcreds"
)

// orgCredKit orgcreds.Routes 要的工具(驗證、讀寫 JSON 的方式和核心的路由一致;不需要資料庫)
func (a *API) orgCredKit() module.API {
	return module.API{
		Svc:           a.Svc,
		Authed:        func(h module.Handler) http.HandlerFunc { return a.authed(handler(h)) },
		AuthedOrAgent: func(h module.Handler) http.HandlerFunc { return a.authedOrAgent(handler(h)) },
		Reply:         reply,
		Read:          read,
		Bad:           bad,
	}
}

// orgCredRoutes 組織憑證(write-only、加密存放)的路由:GET|POST /api/orgs/{org}/integrations/credentials[/{kind}[/delete|/test]]。
// 這是核心機制(core/orgcreds),任何外掛都能登記自己的憑證種類(orgcreds.RegisterKind),所以不放在特定模組裡;
// 沒有任何模組登記種類時路由照樣存在,列表是空的、設定一律 400
func (a *API) orgCredRoutes(mux *http.ServeMux) {
	orgcreds.Routes(mux, a.orgCredKit())
}

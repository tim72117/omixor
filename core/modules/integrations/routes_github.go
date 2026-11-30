package integrations

import (
	"net/http"

	"omixor-core/module"
)

// githubRoutes 組織的 GitHub 設定
//
//	GET  /api/orgs/{org}/integrations/github   GitHub 設定 {repos, saved, updatedAt?, updatedBy?}(成員;角色憑證也可以;沒存過 saved = false)
//	POST /api/orgs/{org}/integrations/github   {repos?, add?, remove?} 修改(組織管理員;repos 整份取代,再套用加減;格式不對 400)
//	POST /api/orgs/{org}/integrations/github/import {repos} 第一次匯入裝置的本機設定(組織管理員;核心存過就不動)→ {imported, skipped, settings}
func githubRoutes(mux *http.ServeMux, a module.API, svc *Service) {
	gh := "/api/orgs/{org}/integrations/github"
	mux.HandleFunc("GET "+gh, a.AuthedOrAgent(getOrg(a, svc.GetGitHubSettings)))
	mux.HandleFunc("POST "+gh, a.Authed(withBody(a, svc.SaveGitHubSettings)))
	mux.HandleFunc("POST "+gh+"/import", a.Authed(withBody(a, svc.ImportGitHubSettings)))
}

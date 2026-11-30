package integrations

import (
	"net/http"

	"omixor-core/module"
)

// gitlabRoutes 組織的 GitLab 設定
//
//	GET  /api/orgs/{org}/integrations/gitlab   GitLab 設定 {baseUrl, projects, saved, updatedAt?, updatedBy?}
//	POST /api/orgs/{org}/integrations/gitlab   {baseUrl?, projects?, add?, remove?} 修改(組織管理員)
//	POST /api/orgs/{org}/integrations/gitlab/import {baseUrl, projects} 第一次匯入(同 GitHub)
func gitlabRoutes(mux *http.ServeMux, a module.API, svc *Service) {
	gl := "/api/orgs/{org}/integrations/gitlab"
	mux.HandleFunc("GET "+gl, a.AuthedOrAgent(getOrg(a, svc.GetGitLabSettings)))
	mux.HandleFunc("POST "+gl, a.Authed(withBody(a, svc.SaveGitLabSettings)))
	mux.HandleFunc("POST "+gl+"/import", a.Authed(withBody(a, svc.ImportGitLabSettings)))
}

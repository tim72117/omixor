package jira

import (
	"net/http"

	"omixor-core/model"
	"omixor-core/module"
)

// jiraBase REST 路由的共同前綴
const jiraBase = "/api/orgs/{org}/integrations/jira"

// routes 註冊這個模組的 API 路由(都只收 omx_ 使用者 token:Authed;角色憑證不行)。憑證不在這裡:用核心的
// POST /api/orgs/{org}/integrations/credentials/jira(kind = jira,method basic 或 pat;先設定網址再存憑證)。
//
//	GET  …/integrations/jira/settings  設定 {baseUrl, email?, isCloud, saved, updatedAt?, updatedBy?}(組織成員;沒存過 saved = false)
//	POST …/integrations/jira/settings  {baseUrl, email?} 整份取代(組織管理員;只收 https;網址換了會刪掉已存的憑證)
//	GET  …/integrations/jira/projects  帳號看得到的 Jira 專案 [{key, name}](組織管理員:會用組織的憑證讀 Jira)
//	POST …/integrations/jira/import    {projects, jql?, includeClosed?, max?, cursor?} 匯入一頁(組織管理員)→ ImportResult
//	                                   (每次最多 100 筆;每個組織一次一個、至少隔 10 秒,否則 429;還有下一頁回 nextCursor)
//
// 組織沒開 development.jira 時專案清單與匯入是 403(設定照常)。
// 專案清單與匯入都是組織管理員:它們動用組織共用的 Jira 憑證、讀得到 Jira 的內容,不是成員的一般讀取。
func routes(mux *http.ServeMux, a module.API) {
	s := newSvc(a.Svc)
	src := s.source()
	mux.HandleFunc("GET "+jiraBase+"/settings", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		x, err := s.GetSettings(p, r.PathValue("org"))
		a.Reply(w, x, err)
	}))
	mux.HandleFunc("POST "+jiraBase+"/settings", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in SettingsInput
		if err := a.Read(r, &in); err != nil {
			a.Bad(w, err)
			return
		}
		x, err := s.SaveSettings(p, r.PathValue("org"), in)
		a.Reply(w, x, err)
	}))
	mux.HandleFunc("GET "+jiraBase+"/projects", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		x, err := s.Projects(r.Context(), p, r.PathValue("org"), src)
		a.Reply(w, x, err)
	}))
	mux.HandleFunc("POST "+jiraBase+"/import", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in ImportInput
		if err := a.Read(r, &in); err != nil {
			a.Bad(w, err)
			return
		}
		x, err := s.Import(r.Context(), p, r.PathValue("org"), in, src)
		a.Reply(w, x, err)
	}))
}

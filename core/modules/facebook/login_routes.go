package facebook

import (
	"net/http"

	"omixor-core/model"
	"omixor-core/module"
)

// Meta 登入的路由(流程與安全說明見 login.go):
//
//	GET  …/facebook/connect          {available, redirectUri, pending}(網頁登入的組織管理員)
//	POST …/facebook/connect          → {url}:授權頁網址,同時設綁定 cookie(網頁登入的組織管理員)
//	POST …/facebook/connect/finish   → {pages:[{id,name}]}:換權杖並存憑證(網頁登入的組織管理員)
//	GET  callbackPath                Meta 導回來(不用登入);一律轉回畫面,結果是固定代碼 fb_connect=ok|denied|expired

const (
	bindCookie = "omx_fb_connect"
	// consoleReturn 回呼之後導回的畫面(server 的 /console/;AI 自動化 › 粉絲專頁)
	consoleReturn = "/console/#/automation?tab=facebook&fb_connect="
)

func loginRoutes(mux *http.ServeMux, a module.API, app *app) {
	mux.HandleFunc("GET "+base+"connect", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		v, err := app.LoginStatus(p, r.PathValue("org"), app.logins.Binding(r))
		a.Reply(w, v, err)
	}))
	mux.HandleFunc("POST "+base+"connect", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		authURL, binding, err := app.StartLogin(r.Context(), p, r.PathValue("org"))
		if err != nil {
			a.Reply(w, nil, err)
			return
		}
		app.logins.SetCookie(w, binding)
		a.Reply(w, map[string]any{"url": authURL}, nil)
	}))
	mux.HandleFunc("POST "+base+"connect/finish", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		v, err := app.FinishLogin(r.Context(), p, r.PathValue("org"), app.logins.Binding(r))
		if err == nil {
			app.logins.SetCookie(w, "")
		}
		a.Reply(w, v, err)
	}))
	mux.HandleFunc("GET "+callbackPath, app.logins.Callback(app.now))
}

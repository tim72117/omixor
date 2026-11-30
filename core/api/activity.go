package api

import (
	"net/http"
	"strconv"

	"omixor-core/model"
	"omixor-core/service"
)

// activityRoutes 動態牆與即時更新(規則在 service/activity.go;只收使用者身分,角色憑證到不了)
func (a *API) activityRoutes(mux *http.ServeMux) {
	base := "/api/orgs/{org}"
	mux.HandleFunc("GET "+base+"/activity", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		page, err := a.Svc.ListActivity(p, r.PathValue("org"), model.ActivityQuery{Before: before, Limit: limit})
		reply(w, page, err)
	}))
	mux.HandleFunc("POST "+base+"/activity", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in model.ActivityInput
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		item, err := a.Svc.PostActivity(p, r.PathValue("org"), in)
		reply(w, item, err)
	}))
	mux.HandleFunc("GET "+base+"/events", a.events)
}

// orgStamp 重新驗證請求的身分(撤銷、停用、登出、移出組織都在這裡擋下)並讀組織的版本戳記
func (a *API) orgStamp(r *http.Request) (*model.Principal, string, error) {
	p, err := a.principal(r)
	if err != nil {
		return nil, "", err
	}
	if p.Agent != nil {
		return nil, "", &service.Error{Code: 403, Msg: "角色身分不能做這件事"}
	}
	stamp, err := a.Svc.OrgChangeStamp(p, r.PathValue("org"))
	return p, stamp, err
}

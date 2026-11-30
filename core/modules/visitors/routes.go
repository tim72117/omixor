package visitors

import (
	"net/http"
	"sync"

	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// readers 一個核心 service 對應一個讀取器:快取與重新整理節流都在讀取器裡,所以 API 路由與 MCP 工具共用同一個(readerOf)
var readers sync.Map // *service.Service → *reader

// installReader 建立 API 路由時呼叫:為這個 service 建一個讀取器並登記(取代舊的)
func installReader(s *service.Service) *reader {
	r := newReader(s)
	readers.Store(s, r)
	return r
}

// readerOf 這個 service 的讀取器;還沒建過(沒有經過路由建立,例如只掛 MCP 端點的測試)就現建一個
func readerOf(s *service.Service) *reader {
	if v, ok := readers.Load(s); ok {
		return v.(*reader)
	}
	v, _ := readers.LoadOrStore(s, newReader(s))
	return v.(*reader)
}

// routes 網站訪客的 API 路由。都只收人的 token(a.Authed;角色憑證不能用),權限在核心服務檢查;
// 憑證(網站後台的管理員 token)走核心的 /api/orgs/{org}/integrations/credentials/visitors(write-only),這裡沒有任何讀回憑證的路由。
//
//	GET  /api/orgs/{org}/integrations/visitors/settings   {baseUrl, name, saved, updatedAt?, updatedBy?}(組織成員)
//	POST /api/orgs/{org}/integrations/visitors/settings   {baseUrl?, name?} 沒給的欄位不動、空字串清掉(組織管理員;網址只收 https,格式不對 400)
//	GET  /api/orgs/{org}/integrations/visitors/overview   ?range=all|30m|12h|1d|7d(預設 1d)&refresh=1 → 統計 + {range, funnel, gates, playerLessons, fetchedAt, stale, rateLimited, staleReason?}
//	                                                      (組織成員;組織沒開 monitoring.visitors 403,設定路由不受影響;沒設網址或憑證 409;上游限流或出錯時有舊資料就回舊的並標 stale,沒有舊資料回 429 / 502)
func routes(mux *http.ServeMux, a module.API) {
	r := installReader(a.Svc)
	const base = "/api/orgs/{org}/integrations/visitors/"
	mux.HandleFunc("GET "+base+"settings", a.Authed(func(w http.ResponseWriter, req *http.Request, p *model.Principal) {
		s, err := r.docs.Get(p, req.PathValue("org"))
		a.Reply(w, s, err)
	}))
	mux.HandleFunc("POST "+base+"settings", a.Authed(func(w http.ResponseWriter, req *http.Request, p *model.Principal) {
		var in SettingsInput
		if err := a.Read(req, &in); err != nil {
			a.Bad(w, err)
			return
		}
		org := req.PathValue("org")
		s, err := r.docs.Save(p, org, in)
		if err == nil {
			r.dropOrg(org) // 換網址:這個組織的快取全部作廢
		}
		a.Reply(w, s, err)
	}))
	mux.HandleFunc("GET "+base+"overview", a.Authed(func(w http.ResponseWriter, req *http.Request, p *model.Principal) {
		q := req.URL.Query()
		v, err := r.Overview(req.Context(), p, req.PathValue("org"), q.Get("range"), q.Get("refresh") == "1" || q.Get("refresh") == "true")
		a.Reply(w, v, err)
	}))
}

package facebook

import (
	"net/http"
	"strconv"

	"omixor-core/model"
	"omixor-core/module"
)

// base REST 路由的共同前綴(路徑不能含 claim、worker、token、pair 這些字樣,module.checkWeb 會擋)
const base = "/api/orgs/{org}/integrations/facebook/"

// routes 註冊這個模組的 API 路由(a.Authed:使用者的 omx_ token 或網頁登入;角色憑證不行。發佈與取消排程只收網頁登入)。憑證不在這裡:用核心的
// POST /api/orgs/{org}/integrations/credentials/facebook(kind = facebook,method page_tokens;秘密 {"pages":[{"id","token"}]},驗證過才存)。
//
//	GET  …/facebook/settings                 {apiVersion, effectiveVersion, pages:[{id,name}], saved, …}(組織成員)
//	POST …/facebook/settings                 {apiVersion?, pages?} 沒給的欄位不動(組織管理員)
//	GET  …/facebook/pages                    ?refresh=1 → {connected, apiVersion, pages:[{id,name,category,link,picture,fanCount,followersCount,error?}], fetchedAt, stale, rateLimited, staleReason?}(成員;快取 60 秒)
//	GET  …/facebook/posts                    ?page=(id 或名稱,省略 = 全部)&limit=(1–50,預設 10)&insights=0|1(預設 1)&refresh=1 → {pages:[{pageId,pageName,posts,error?,fetchedAt,stale,…}]}
//	GET  …/facebook/insights                 ?page=&period=day|week|days_28&days=1–90&refresh=1 → {pages:[{pageId,pageName,period,metrics,…}]}(快取 5 分鐘)
//	GET  …/facebook/scheduled                ?page=&refresh=1 → {pages:[{pageId,pageName,scheduled,…}]}
//	GET  …/facebook/drafts                   ?state=draft|scheduled|published|all(預設 all)&page=&limit= → {drafts, total}(成員)
//	GET  …/facebook/drafts/{id}              一份草稿(成員)
//	POST …/facebook/drafts                   {id?, version?, pageId?|page?, message?, link?, imageAttachment?, proposedTime?, source?} 新增或修改草稿(任何成員;version 不符 409)
//	POST …/facebook/drafts/{id}/delete       草稿的作者或組織管理員(排程中、發佈中、結果不明的 409)
//	POST …/facebook/drafts/{id}/publish      {confirm:true, when?:RFC3339, version?} 發佈或排程(網頁登入的組織管理員;when 要在 10 分鐘到 75 天後)
//	POST …/facebook/drafts/{id}/resolve      {confirm:true, outcome:"published"|"retry"} 發佈結果不明的草稿,人到專頁確認後處理(網頁登入的組織管理員)
//	POST …/facebook/scheduled/{id}/cancel    {confirm:true, page} 取消排程貼文(網頁登入的組織管理員)
//
// 組織沒開 automation.facebook:讀取、存草稿、發佈、排程、處理結果不明都是 403(和 MCP 一致)。照常能用的:設定、Meta 登入、刪草稿、
// 取消排程,以及組織管理員看排程清單(找得到要取消的)。
//
// 讀取:沒設憑證 409;上游限流或出錯時有舊資料就回舊的並標 stale,沒有舊資料回 429 / 502。
// 發佈與取消排程只有網頁登入的組織管理員(omx_ token、角色與 OAuth 一律 403),body 沒有 confirm:true 是 400(見 publish.go)。
func routes(mux *http.ServeMux, a module.API) {
	app := installApp(a.Svc)
	org := func(r *http.Request) string { return r.PathValue("org") }
	flag := func(r *http.Request, k string) bool { v := r.URL.Query().Get(k); return v == "1" || v == "true" }
	num := func(r *http.Request, k string) int { n, _ := strconv.Atoi(r.URL.Query().Get(k)); return n }
	// body 讀進 in;格式錯誤回 400 並讓路由停下
	readBody := func(w http.ResponseWriter, r *http.Request, in any) bool {
		if err := a.Read(r, in); err != nil {
			a.Bad(w, err)
			return false
		}
		return true
	}
	get := func(path string, f func(r *http.Request, p *model.Principal) (any, error)) {
		mux.HandleFunc("GET "+base+path, a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			v, err := f(r, p)
			a.Reply(w, v, err)
		}))
	}

	loginRoutes(mux, a, app)

	get("settings", func(r *http.Request, p *model.Principal) (any, error) { return app.docs.Get(p, org(r)) })
	mux.HandleFunc("POST "+base+"settings", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in SettingsInput
		if !readBody(w, r, &in) {
			return
		}
		s, err := app.docs.Save(p, org(r), in)
		if err == nil {
			app.dropOrg(org(r)) // 換版本或專頁清單:這個組織的快取全部作廢
		}
		a.Reply(w, s, err)
	}))
	get("pages", func(r *http.Request, p *model.Principal) (any, error) {
		return app.Pages(r.Context(), p, org(r), flag(r, "refresh"))
	})
	get("posts", func(r *http.Request, p *model.Principal) (any, error) {
		ins := r.URL.Query().Get("insights") != "0" && r.URL.Query().Get("insights") != "false"
		return app.Posts(r.Context(), p, org(r), PostsQuery{Page: r.URL.Query().Get("page"), Limit: num(r, "limit"), Insights: ins, Refresh: flag(r, "refresh")})
	})
	get("insights", func(r *http.Request, p *model.Principal) (any, error) {
		q := r.URL.Query()
		return app.Insights(r.Context(), p, org(r), InsightsQuery{Page: q.Get("page"), Period: q.Get("period"), Days: num(r, "days"), Refresh: flag(r, "refresh")})
	})
	get("scheduled", func(r *http.Request, p *model.Principal) (any, error) {
		return app.Scheduled(r.Context(), p, org(r), r.URL.Query().Get("page"), flag(r, "refresh"))
	})
	get("drafts", func(r *http.Request, p *model.Principal) (any, error) {
		q := r.URL.Query()
		return app.ListDrafts(r.Context(), p, org(r), DraftQuery{State: q.Get("state"), Page: q.Get("page"), Limit: num(r, "limit")})
	})
	get("drafts/{id}", func(r *http.Request, p *model.Principal) (any, error) {
		return app.GetDraft(r.Context(), p, org(r), r.PathValue("id"))
	})
	mux.HandleFunc("POST "+base+"drafts", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in DraftInput
		if !readBody(w, r, &in) {
			return
		}
		d, err := app.SaveDraft(r.Context(), p, org(r), in)
		a.Reply(w, d, err)
	}))
	mux.HandleFunc("POST "+base+"drafts/{id}/delete", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		v, err := app.DeleteDraft(r.Context(), p, org(r), r.PathValue("id"))
		a.Reply(w, v, err)
	}))
	mux.HandleFunc("POST "+base+"drafts/{id}/publish", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in PublishInput
		if !readBody(w, r, &in) {
			return
		}
		v, err := app.Publish(r.Context(), p, org(r), r.PathValue("id"), in)
		a.Reply(w, v, err)
	}))
	mux.HandleFunc("POST "+base+"drafts/{id}/resolve", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in ResolveInput
		if !readBody(w, r, &in) {
			return
		}
		v, err := app.Resolve(r.Context(), p, org(r), r.PathValue("id"), in)
		a.Reply(w, v, err)
	}))
	mux.HandleFunc("POST "+base+"scheduled/{id}/cancel", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in CancelInput
		if !readBody(w, r, &in) {
			return
		}
		v, err := app.CancelScheduled(r.Context(), p, org(r), r.PathValue("id"), in)
		a.Reply(w, v, err)
	}))
}

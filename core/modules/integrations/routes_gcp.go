package integrations

import (
	"net/http"

	"omixor-core/model"
	"omixor-core/module"
)

// gcpRoutes 組織的 GCP 唯讀整合(Cloud Run、Logging、Monitoring)。都只收人的 token(a.Authed;角色憑證不能用),
// 權限在 gcpReader 裡檢查:成員可讀、組織管理員可改設定;只能讀設定好的專案、服務與 Job。
//
//	GET  /api/orgs/{org}/integrations/gcp/settings    {project, region, services, jobs, saved, auth, allowedProjects?, updatedAt?, updatedBy?}
//	POST /api/orgs/{org}/integrations/gcp/settings    {project?, region?, services?, jobs?} 沒給的欄位不動(組織管理員);
//	                                                  用 ADC 時專案不在伺服器允許清單 403;格式不對 400
//	POST /api/orgs/{org}/integrations/gcp/import      {project, region, services, jobs} 第一次匯入舊裝置的設定(組織管理員;核心存過就不動;
//	                                                  格式不對或 ADC 不允許的項目略過)→ {imported, skipped, settings}
//	GET  /api/orgs/{org}/integrations/gcp/overview    ?refresh=1 服務與 Job 的狀態 {services, jobs, fetchedAt, stale, rateLimited, …};未設定 409
//	GET  /api/orgs/{org}/integrations/gcp/revisions   ?service= 最近的版本
//	GET  /api/orgs/{org}/integrations/gcp/executions  ?job= 最近的執行
//	GET  /api/orgs/{org}/integrations/gcp/logs        ?service= 或 ?job=(擇一)&severity=ERROR&hours=24&contains=&limit=50(最多 500;輸出遮機密)
//	GET  /api/orgs/{org}/integrations/gcp/metrics     ?service=&hours=24(最多 720)請求量、延遲 p95、執行個體數 + totals
//
// 上游限流(429、配額)時回快取的舊資料並標 rateLimited = true;沒有舊資料回 429。重新整理(refresh)最快每 10 秒一次。
func gcpRoutes(r *gcpReader) func(mux *http.ServeMux, a module.API) {
	return func(mux *http.ServeMux, a module.API) {
		base := "GET /api/orgs/{org}/integrations/gcp/"
		mux.HandleFunc(base+"settings", a.Authed(func(w http.ResponseWriter, req *http.Request, p *model.Principal) {
			v, err := r.GetSettings(req.Context(), p, req.PathValue("org"))
			a.Reply(w, v, err)
		}))
		mux.HandleFunc("POST /api/orgs/{org}/integrations/gcp/settings", a.Authed(func(w http.ResponseWriter, req *http.Request, p *model.Principal) {
			var in GCPSettingsInput
			if err := a.Read(req, &in); err != nil {
				a.Bad(w, err)
				return
			}
			v, err := r.SaveSettings(req.Context(), p, req.PathValue("org"), in)
			a.Reply(w, v, err)
		}))
		mux.HandleFunc("POST /api/orgs/{org}/integrations/gcp/import", a.Authed(func(w http.ResponseWriter, req *http.Request, p *model.Principal) {
			var in GCPImport
			if err := a.Read(req, &in); err != nil {
				a.Bad(w, err)
				return
			}
			v, err := r.ImportSettings(req.Context(), p, req.PathValue("org"), in)
			a.Reply(w, v, err)
		}))
		mux.HandleFunc(base+"overview", a.Authed(readHandler(a, func(req *http.Request, p *model.Principal, org string) (any, error) {
			return r.Overview(req.Context(), p, org, refreshParam(req))
		})))
		mux.HandleFunc(base+"revisions", a.Authed(readHandler(a, func(req *http.Request, p *model.Principal, org string) (any, error) {
			return r.Revisions(req.Context(), p, org, req.URL.Query().Get("service"), refreshParam(req))
		})))
		mux.HandleFunc(base+"executions", a.Authed(readHandler(a, func(req *http.Request, p *model.Principal, org string) (any, error) {
			return r.Executions(req.Context(), p, org, req.URL.Query().Get("job"), refreshParam(req))
		})))
		mux.HandleFunc(base+"logs", a.Authed(readHandler(a, func(req *http.Request, p *model.Principal, org string) (any, error) {
			q, err := gcpLogQueryOf(req)
			if err != nil {
				return nil, err
			}
			return r.Logs(req.Context(), p, org, q, refreshParam(req))
		})))
		mux.HandleFunc(base+"metrics", a.Authed(readHandler(a, func(req *http.Request, p *model.Principal, org string) (any, error) {
			hours, err := queryInt(req, "hours")
			if err != nil {
				return nil, err
			}
			return r.Metrics(req.Context(), p, org, req.URL.Query().Get("service"), hours, refreshParam(req))
		})))
	}
}

func gcpLogQueryOf(req *http.Request) (GCPLogQuery, error) {
	qs := req.URL.Query()
	q := GCPLogQuery{Service: qs.Get("service"), Job: qs.Get("job"), Severity: qs.Get("severity"), Contains: qs.Get("contains")}
	var err error
	if q.Hours, err = queryInt(req, "hours"); err != nil {
		return q, err
	}
	q.Limit, err = queryInt(req, "limit")
	return q, err
}

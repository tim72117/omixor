package integrations

import (
	"net/http"
	"strconv"

	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// gitlabReadRoutes 組織追蹤的 GitLab 專案的唯讀查詢(人類 omx_ token、組織成員;角色憑證與唯讀 OAuth 以外的身分都不行;
// 只能查組織追蹤清單裡的專案,其他 403)。專案路徑含 /,所以用 query 參數 project 帶(group/sub/project 或數字 id)
//
//	GET /api/orgs/{org}/integrations/gitlab/overview?refresh=1               概況:專案、開著的 MR、最近 pipelines;快取 60 秒,refresh 每組織至少隔 10 秒
//	GET /api/orgs/{org}/integrations/gitlab/pipelines/{id}/jobs?project=     jobs 與 stage 順序
//	GET /api/orgs/{org}/integrations/gitlab/jobs/{id}/log?project=&lines=    job 紀錄最後幾行(預設 120,最多 500;已遮蔽機密)
//	GET /api/orgs/{org}/integrations/gitlab/mr?project=&iid=                 MR 說明、核准與變更檔案
func gitlabReadRoutes(mux *http.ServeMux, a module.API, g *gitlabReader) {
	gl := "GET /api/orgs/{org}/integrations/gitlab"
	mux.HandleFunc(gl+"/overview", a.Authed(readHandler(a, func(r *http.Request, p *model.Principal, org string) (any, error) {
		return g.Overview(r.Context(), p, org, refreshParam(r))
	})))
	mux.HandleFunc(gl+"/pipelines/{id}/jobs", a.Authed(readHandler(a, func(r *http.Request, p *model.Principal, org string) (any, error) {
		id, err := glIntValue(r.PathValue("id"), "pipeline id")
		if err != nil {
			return nil, err
		}
		return g.Jobs(r.Context(), p, org, r.URL.Query().Get("project"), id)
	})))
	mux.HandleFunc(gl+"/jobs/{id}/log", a.Authed(readHandler(a, func(r *http.Request, p *model.Principal, org string) (any, error) {
		id, err := glIntValue(r.PathValue("id"), "job id")
		if err != nil {
			return nil, err
		}
		lines := 0
		if s := r.URL.Query().Get("lines"); s != "" {
			if lines, err = glIntValue(s, "lines"); err != nil {
				return nil, err
			}
		}
		return g.JobLog(r.Context(), p, org, r.URL.Query().Get("project"), id, lines)
	})))
	mux.HandleFunc(gl+"/mr", a.Authed(readHandler(a, func(r *http.Request, p *model.Principal, org string) (any, error) {
		iid, err := glIntValue(r.URL.Query().Get("iid"), "iid")
		if err != nil {
			return nil, err
		}
		return g.MR(r.Context(), p, org, r.URL.Query().Get("project"), iid)
	})))
}

// glIntValue 正整數;不是回 400
func glIntValue(s, what string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, service.Fail(400, "%s must be a positive integer", what)
	}
	return n, nil
}

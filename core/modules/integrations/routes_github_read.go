package integrations

import (
	"net/http"

	"omixor-core/model"
	"omixor-core/module"
)

// githubReadRoutes 組織追蹤中 repo 的 GitHub 唯讀資料(用組織加密存放的 GitHub 憑證讀;只有 omx_ 使用者 token:Authed,角色憑證與瀏覽器 cookie 預設都不行)。
// 成員才能讀;repo 只能是組織追蹤清單裡的(不在清單 403);repo 名稱含 /,所以放在 query。
//
//	GET /api/orgs/{org}/integrations/github/overview?refresh=true             概況 {fetchedAt, repos[{repo, info, error?, openPulls, recentRuns, failedRuns}], rateLimit?, rateLimited}
//	GET /api/orgs/{org}/integrations/github/runs?repo=&branch=&status=&workflow=&limit=  執行紀錄 {repo, total, runs}
//	GET /api/orgs/{org}/integrations/github/runs/{id}/jobs?repo=              一次執行的工作 [job]
//	GET /api/orgs/{org}/integrations/github/jobs/{id}/log?repo=&lines=        job log 最後幾行(預設 120,最多 500;已遮蔽機密){repo, job, lines, tail}
//	GET /api/orgs/{org}/integrations/github/pull?repo=&number=                PR 詳情 {pull, body, files, …}
//
// 沒設 GitHub 憑證 404;上游錯誤(憑證被拒、repo 不存在、限流)是固定句子,不帶 token 與上游內容。
func githubReadRoutes(mux *http.ServeMux, a module.API, g *githubReader) {
	gh := "GET /api/orgs/{org}/integrations/github"
	mux.HandleFunc(gh+"/overview", a.Authed(readHandler(a, func(r *http.Request, p *model.Principal, org string) (any, error) {
		return g.Overview(r.Context(), p, org, refreshParam(r))
	})))
	mux.HandleFunc(gh+"/runs", a.Authed(readHandler(a, func(r *http.Request, p *model.Principal, org string) (any, error) {
		q := r.URL.Query()
		limit, err := optInt(q.Get("limit"), "limit")
		if err != nil {
			return nil, err
		}
		return g.Runs(r.Context(), p, org, GHRunsQuery{Repo: q.Get("repo"), Branch: q.Get("branch"),
			Status: q.Get("status"), Workflow: q.Get("workflow"), Limit: limit})
	})))
	mux.HandleFunc(gh+"/runs/{id}/jobs", a.Authed(readHandler(a, func(r *http.Request, p *model.Principal, org string) (any, error) {
		id, err := optInt(r.PathValue("id"), "run id")
		if err != nil {
			return nil, err
		}
		return g.RunJobs(r.Context(), p, org, r.URL.Query().Get("repo"), id)
	})))
	mux.HandleFunc(gh+"/jobs/{id}/log", a.Authed(readHandler(a, func(r *http.Request, p *model.Principal, org string) (any, error) {
		id, err := optInt(r.PathValue("id"), "job id")
		if err != nil {
			return nil, err
		}
		lines, err := queryInt(r, "lines")
		if err != nil {
			return nil, err
		}
		return g.JobLog(r.Context(), p, org, r.URL.Query().Get("repo"), id, lines)
	})))
	mux.HandleFunc(gh+"/pull", a.Authed(readHandler(a, func(r *http.Request, p *model.Principal, org string) (any, error) {
		n, err := queryInt(r, "number")
		if err != nil {
			return nil, err
		}
		return g.Pull(r.Context(), p, org, r.URL.Query().Get("repo"), n)
	})))
}

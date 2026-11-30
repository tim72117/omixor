package integrations

import (
	"omixor-core/httperr"
)

// GitHub 的 MCP 工具:github、github_runs、github_run、github_pull(名稱與參數同 console 原本的工具,舊的用戶端照用)。
// 輸出是讀取器的結果(GHOverview 等,JSON 欄位同 REST 路由);狀態字都是英文

const (
	ghToolOverviewRuns = 30 // 概況每個 repo 的 recentRuns 最多幾筆(讀取器給 30)
	ghToolRunLogJobs   = 3  // github_run log=true 最多看幾個失敗的 job
)

func githubToolSpecs() []toolSpec {
	repo := pStr("owner/name; may be omitted when only one repo is tracked")
	return []toolSpec{
		{name: "github", title: "GitHub overview", feature: featureRepos, fn: ghOverviewTool,
			desc: "List the GitHub repos this organization tracks, with open PRs (including check results) and recent Actions runs. " +
				"The data is cached for about a minute; refresh=true re-reads from GitHub first (at most once every 10 seconds per organization). Read-only. " +
				"An organization admin must first track repos and save a GitHub credential in the organization's integration settings.",
			schema: schemaObj(map[string]any{
				"repo":    pStr("Only this repo (owner/name)"),
				"limit":   pInt("Maximum recent runs per repo, default 10, max 30"),
				"refresh": pBool("Re-read from GitHub first"),
			})},
		{name: "github_runs", title: "List GitHub Actions runs", feature: featureRepos, fn: ghRunsTool,
			desc: "Query a tracked repo's Actions run history directly from GitHub, newest first, filterable by branch, status, and workflow. Read-only.",
			schema: schemaObj(map[string]any{
				"repo":     repo,
				"branch":   pStr("Branch"),
				"status":   pEnum("Status filter", "failure", "success", "in_progress", "queued", "completed", "cancelled"),
				"workflow": pStr("Workflow file name (ci.yml) or workflow name"),
				"limit":    pInt("Number of runs, default 20, max 100"),
			})},
		{name: "github_run", title: "GitHub Actions run details", feature: featureRepos, fn: ghRunTool,
			desc: "The jobs and steps of one Actions run; with log=true, also the last lines of up to 3 failed job logs (to find the failure cause). Secrets in logs are masked. Read-only.",
			schema: schemaObj(map[string]any{
				"id":    pInt("Run id (the id from github / github_runs)"),
				"repo":  repo,
				"log":   pBool("Include the last lines of failed job logs"),
				"lines": pInt("Number of log lines, default 80, min 10, max 400"),
			}, "id")},
		{name: "github_pull", title: "GitHub PR details", feature: featureRepos, fn: ghPullTool,
			desc: "A PR's description, branches, check results, and list of changed files. Read-only; to change code, work on a new branch and wait for a person to approve.",
			schema: schemaObj(map[string]any{
				"number": pInt("PR number"),
				"repo":   repo,
			}, "number")},
	}
}

// resolveRepo 呼叫者給的 repo(owner/name,可以是網址)換成追蹤清單裡的寫法;沒給且只追蹤一個就用它。
// 順便做成員與憑證檢查(同讀取器),不在清單 403
func (g *githubReader) resolveRepo(r toolReq, raw string) (string, error) {
	tracked, _, err := g.authorize(r.ctx, r.p, r.org)
	if err != nil {
		return "", err
	}
	return resolveTracked(raw, tracked, "repo (owner/name)", "GitHub", func(s string) (string, error) { return ghRepoArg(tracked, s) })
}

func ghOverviewTool(r toolReq) (any, error) {
	only, err := resolveIfGiven(r.args.Str("repo"), func(s string) (string, error) { return r.rs.gh.resolveRepo(r, s) })
	if err != nil {
		return nil, err
	}
	refresh, _ := r.args.Bool("refresh")
	ov, err := r.rs.gh.Overview(r.ctx, r.p, r.org, refresh)
	if err != nil {
		return nil, err
	}
	limit := intArg(r.args, "limit", 10, 1, ghToolOverviewRuns)
	out := *ov // 快取共用的內容不能改:複製外層,逐個 repo 複製後再裁 recentRuns
	out.Repos = []GHRepoReport{}
	for _, rep := range ov.Repos {
		if only != "" && rep.Repo != only {
			continue
		}
		rep.RecentRuns = head(rep.RecentRuns, limit)
		out.Repos = append(out.Repos, rep)
	}
	return out, nil
}

func ghRunsTool(r toolReq) (any, error) {
	repo, err := r.rs.gh.resolveRepo(r, r.args.Str("repo"))
	if err != nil {
		return nil, err
	}
	status, err := r.args.OptionalEnum("status", []string{"failure", "success", "in_progress", "queued", "completed", "cancelled"})
	if err != nil {
		return nil, err
	}
	limit, _ := r.args.Int("limit")
	return r.rs.gh.Runs(r.ctx, r.p, r.org, GHRunsQuery{Repo: repo, Branch: r.args.Str("branch"), Status: status,
		Workflow: r.args.Str("workflow"), Limit: limit})
}

// ghFailedJobLog github_run log=true 時,一個失敗 job 的 log 尾巴(讀不到時 Error 是給人看的句子)
type ghFailedJobLog struct {
	Job   string `json:"job"`
	Tail  string `json:"tail,omitempty"`
	Error string `json:"error,omitempty"`
}

// ghRunToolResult github_run 的輸出:讀取器的 GHRunDetail(run、jobs、failedSteps)加上 logs
type ghRunToolResult struct {
	GHRunDetail
	Logs []ghFailedJobLog `json:"logs,omitempty"`
}

func ghRunTool(r toolReq) (any, error) {
	id, err := positiveArg(r.args, "id")
	if err != nil {
		return nil, err
	}
	repo, err := r.rs.gh.resolveRepo(r, r.args.Str("repo"))
	if err != nil {
		return nil, err
	}
	d, err := r.rs.gh.Run(r.ctx, r.p, r.org, repo, id)
	if err != nil {
		return nil, err
	}
	out := ghRunToolResult{GHRunDetail: *d}
	if want, _ := r.args.Bool("log"); want {
		out.Logs = r.rs.gh.failedJobLogs(r, repo, d.Jobs, intArg(r.args, "lines", 80, 10, 400))
	}
	return out, nil
}

// failedJobLogs 前幾個失敗 job 的 log 尾巴;單一 job 讀失敗不影響其他(該筆帶 error)
func (g *githubReader) failedJobLogs(r toolReq, repo string, jobs []GHJob, lines int) []ghFailedJobLog {
	logs := []ghFailedJobLog{}
	for _, j := range jobs {
		if len(logs) >= ghToolRunLogJobs {
			break
		}
		if !ghBad(j.Status, j.Conclusion) {
			continue
		}
		l, err := g.JobLog(r.ctx, r.p, r.org, repo, j.ID, lines)
		if err != nil {
			logs = append(logs, ghFailedJobLog{Job: j.Name, Error: httperr.Report("GitHub failed job log", err).Msg})
			continue
		}
		logs = append(logs, ghFailedJobLog{Job: j.Name, Tail: l.Tail})
	}
	return logs
}

func ghPullTool(r toolReq) (any, error) {
	n, err := positiveArg(r.args, "number")
	if err != nil {
		return nil, err
	}
	repo, err := r.rs.gh.resolveRepo(r, r.args.Str("repo"))
	if err != nil {
		return nil, err
	}
	return r.rs.gh.Pull(r.ctx, r.p, r.org, repo, n)
}

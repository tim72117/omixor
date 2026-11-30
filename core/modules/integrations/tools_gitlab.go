package integrations

import "strings"

// GitLab 的 MCP 工具:gitlab、gitlab_jobs、gitlab_job_log、gitlab_mr(參數的寫法對齊 GitHub 的工具:project 對應 repo)。
// 輸出是讀取器的結果(GLOverview 等,JSON 欄位同 REST 路由)

const glToolDefaultPipelines = 10

func gitlabToolSpecs() []toolSpec {
	project := pStr("Project path (group/project, subgroups allowed) or numeric id; may be omitted when only one project is tracked")
	return []toolSpec{
		{name: "gitlab", title: "GitLab overview", feature: featureRepos, fn: glOverviewTool,
			desc: "List the GitLab projects this organization tracks, with open merge requests and recent pipelines. " +
				"The data is cached for about a minute; refresh=true re-reads from GitLab first (at most once every 10 seconds per organization). Read-only. " +
				"An organization admin must first set the GitLab URL, track projects and save a GitLab credential in the organization's integration settings.",
			schema: schemaObj(map[string]any{
				"project": pStr("Only this project (group/project or numeric id)"),
				"limit":   pInt("Maximum recent pipelines per project, default 10, max 100"),
				"refresh": pBool("Re-read from GitLab first"),
			})},
		{name: "gitlab_jobs", title: "GitLab pipeline jobs", feature: featureRepos, fn: glJobsTool,
			desc: "The jobs of one pipeline with their stage order and status (the pipeline id comes from gitlab). Read-only.",
			schema: schemaObj(map[string]any{
				"pipeline": pInt("Pipeline id (the id from gitlab)"),
				"project":  project,
			}, "pipeline")},
		{name: "gitlab_job_log", title: "GitLab job log", feature: featureRepos, fn: glJobLogTool,
			desc: "The last lines of one job's log (to find why it failed; the job id comes from gitlab_jobs). Secrets in logs are masked. Read-only.",
			schema: schemaObj(map[string]any{
				"job":     pInt("Job id (the id from gitlab_jobs)"),
				"project": project,
				"lines":   pInt("Number of log lines, default 120, min 10, max 500"),
			}, "job")},
		{name: "gitlab_mr", title: "GitLab MR details", feature: featureRepos, fn: glMRTool,
			desc: "A merge request's description, branches, approvals, pipeline and list of changed files. Read-only; to change code, work on a new branch and wait for a person to approve.",
			schema: schemaObj(map[string]any{
				"iid":     pInt("Merge request iid (the number shown as !N)"),
				"project": project,
			}, "iid")},
	}
}

// resolveProject 呼叫者給的 project 換成追蹤清單裡的寫法;沒給且只追蹤一個就用它(成員、憑證檢查同讀取器;不在清單 403)
func (g *gitlabReader) resolveProject(r toolReq, raw string) (string, error) {
	s, err := g.open(r.ctx, r.p, r.org)
	if err != nil {
		return "", err
	}
	return resolveTracked(raw, s.settings.Projects, "project (group/project or numeric id)", "GitLab", s.project)
}

func glOverviewTool(r toolReq) (any, error) {
	only, err := resolveIfGiven(r.args.Str("project"), func(s string) (string, error) { return r.rs.gl.resolveProject(r, s) })
	if err != nil {
		return nil, err
	}
	refresh, _ := r.args.Bool("refresh")
	ov, err := r.rs.gl.Overview(r.ctx, r.p, r.org, refresh)
	if err != nil {
		return nil, err
	}
	return glLimited(ov, only, intArg(r.args, "limit", glToolDefaultPipelines, 1, 100)), nil
}

// glLimited 概況只留 only 這個專案(空 = 全部),每個專案的 pipeline 最多 limit 筆。複製後再改:快取共用的內容不能動
func glLimited(ov GLOverview, only string, limit int) GLOverview {
	match := func(project string) bool { return only == "" || strings.EqualFold(project, only) }
	out := ov
	out.Projects, out.MRs, out.Pipelines, out.Errors = []GLProject{}, []GLMergeRequest{}, []GLPipeline{}, map[string]string{}
	for _, p := range ov.Projects {
		if match(p.Key) {
			out.Projects = append(out.Projects, p)
		}
	}
	for _, m := range ov.MRs {
		if match(m.Project) {
			out.MRs = append(out.MRs, m)
		}
	}
	count := map[string]int{}
	for _, p := range ov.Pipelines {
		if match(p.Project) && count[p.Project] < limit {
			count[p.Project]++
			out.Pipelines = append(out.Pipelines, p)
		}
	}
	for k, v := range ov.Errors {
		if match(k) {
			out.Errors[k] = v
		}
	}
	return out
}

func glJobsTool(r toolReq) (any, error) {
	id, err := positiveArg(r.args, "pipeline")
	if err != nil {
		return nil, err
	}
	project, err := r.rs.gl.resolveProject(r, r.args.Str("project"))
	if err != nil {
		return nil, err
	}
	return r.rs.gl.Jobs(r.ctx, r.p, r.org, project, id)
}

func glJobLogTool(r toolReq) (any, error) {
	id, err := positiveArg(r.args, "job")
	if err != nil {
		return nil, err
	}
	project, err := r.rs.gl.resolveProject(r, r.args.Str("project"))
	if err != nil {
		return nil, err
	}
	lines, _ := r.args.Int("lines") // 讀取器套預設並夾在 10–500
	return r.rs.gl.JobLog(r.ctx, r.p, r.org, project, id, lines)
}

func glMRTool(r toolReq) (any, error) {
	iid, err := positiveArg(r.args, "iid")
	if err != nil {
		return nil, err
	}
	project, err := r.rs.gl.resolveProject(r, r.args.Str("project"))
	if err != nil {
		return nil, err
	}
	return r.rs.gl.MR(r.ctx, r.p, r.org, project, iid)
}

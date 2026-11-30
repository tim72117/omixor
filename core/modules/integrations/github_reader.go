package integrations

import (
	"context"
	"fmt"
	"net/url"
	"omixor-core/egress"
	"omixor-core/snapcache"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"omixor-core/model"
	"omixor-core/redact"
	"omixor-core/service"
)

// githubReader GitHub 唯讀服務:追蹤中 repo 的概況、Actions 執行與 job log、PR 詳情。
// 權限:組織成員才能讀,而且只有組織追蹤清單裡的 repo(共用的組織 token 不能拿來讀任意 repo)。
// 快取全在記憶體、不背景輪詢(讀的時候才抓):ETag 條件請求;概況快照 60 秒內共用(singleflight 合併同時的請求);
// refresh 每個組織 10 秒最多生效一次;額度剩不到 10% 時改回舊快照並標 rateLimited。
type githubReader struct {
	deps  githubDeps
	etags *egress.ETagCache
	rate  ghRateTracker

	flight singleflight.Group

	snaps    *snapcache.Cache[GHOverview] // org → 最近一次概況;sig = 憑證指紋 + 追蹤清單(換憑證或清單變了就不能沿用)
	refresh  *snapcache.Gate
	fetchSem chan struct{} // 概況同時抓幾個 repo
}

const (
	ghOverviewJobs   = 4
	ghDefaultLogLine = 120
	ghMaxLogLines    = 500
	ghMaxRunsLimit   = 100
	ghDefaultRuns    = 20
	ghFetchTimeout   = 2 * time.Minute
)

func newGitHubReader(deps githubDeps) *githubReader {
	return &githubReader{
		deps:     deps,
		etags:    egress.NewETagCache(2000),
		snaps:    snapcache.New[GHOverview](deps.now, cacheEvictAfter),
		refresh:  snapcache.NewGate(),
		fetchSem: make(chan struct{}, ghOverviewJobs),
	}
}

// ---- 輸出格式 ----

// GHRateInfo 已知的 GitHub 額度(沒看過標頭時整個欄位省略)
type GHRateInfo struct {
	Limit     int         `json:"limit"`
	Remaining int         `json:"remaining"`
	ResetAt   *model.Time `json:"resetAt,omitempty"`
}

// GHRepoReport 一個追蹤中 repo 的概況;讀不到時 Error 有固定句子、其他欄位是空的
type GHRepoReport struct {
	Repo       string   `json:"repo"`
	Info       *GHRepo  `json:"info"`
	Error      string   `json:"error,omitempty"`
	OpenPulls  []GHPull `json:"openPulls"`
	RecentRuns []GHRun  `json:"recentRuns"`
	FailedRuns int      `json:"failedRuns"`
}

// GHOverview 追蹤中 repo 的概況
type GHOverview struct {
	FetchedAt *model.Time    `json:"fetchedAt"`
	Repos     []GHRepoReport `json:"repos"`
	RateLimit *GHRateInfo    `json:"rateLimit,omitempty"`
	// RateLimited 額度快用完或被限流:內容是舊快照(看 FetchedAt),或抓到一半被限流而不完整;新抓成功的資料是 false(額度看 RateLimit)
	RateLimited bool `json:"rateLimited"`
}

// GHRunsQuery 執行紀錄的篩選
type GHRunsQuery struct {
	Repo     string
	Branch   string
	Status   string // queued、in_progress、completed,或結論 success、failure…(GitHub 的 status 參數)
	Workflow string // workflow 檔名(ci.yml)或名稱
	Limit    int    // 預設 20,1–100
}

// GHRunList 執行紀錄
type GHRunList struct {
	Repo  string  `json:"repo"`
	Total int     `json:"total"`
	Runs  []GHRun `json:"runs"`
}

// GHRunDetail 一次執行與它的工作
type GHRunDetail struct {
	Run         GHRun    `json:"run"`
	Jobs        []GHJob  `json:"jobs"`
	FailedSteps []string `json:"failedSteps"` // "工作名 › 步驟名"
}

// GHJobLog job log 的最後幾行(已遮蔽機密)
type GHJobLog struct {
	Repo  string `json:"repo"`
	Job   int    `json:"job"`
	Lines int    `json:"lines"`
	Tail  string `json:"tail"`
}

// ---- 共用:權限、repo、憑證 ----

// authorize 成員檢查 + 取憑證;回傳這個組織追蹤的 repo 清單與帶憑證的 session
func (g *githubReader) authorize(ctx context.Context, p *model.Principal, org string) ([]string, *ghSession, error) {
	if g.deps.Access == nil {
		return nil, nil, service.Fail(503, "GitHub access is not configured on this server")
	}
	if err := g.deps.Access(p, org); err != nil {
		return nil, nil, err
	}
	repos, err := g.deps.Repos(org)
	if err != nil {
		return nil, nil, err
	}
	cred, err := g.deps.Tokens.Token(ctx, org, CredGitHub)
	if err != nil {
		return nil, nil, err
	}
	return repos, &ghSession{r: g, secret: cred.Secret, fp: egress.Fingerprint(cred.Secret)}, nil
}

// ghRepoArg 呼叫者給的 repo → 追蹤清單裡的寫法。格式不對 400;不在清單 403(不洩漏 repo 存不存在)
func ghRepoArg(tracked []string, raw string) (string, error) {
	n, ok := NormalizeGitHubRepo(raw)
	if !ok {
		return "", service.Fail(400, "repo must be written as owner/name")
	}
	if t, ok := pickTracked(tracked, n); ok {
		if ghPathSegment(t) {
			return "", service.Fail(400, "repo must be written as owner/name")
		}
		return t, nil
	}
	return "", service.Fail(403, "this repository is not tracked by the organization; ask an organization admin to add it in the GitHub settings")
}

// ghPathSegment owner 或 name 是 "." 或 ".." 會讓路徑跑掉
func ghPathSegment(repo string) bool {
	for _, seg := range strings.Split(repo, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

func (g *githubReader) repoSession(ctx context.Context, p *model.Principal, org, repo string) (string, *ghSession, error) {
	tracked, s, err := g.authorize(ctx, p, org)
	if err != nil {
		return "", nil, err
	}
	r, err := ghRepoArg(tracked, repo)
	return r, s, err
}

func ghPositive(name string, n int) error {
	if n <= 0 {
		return service.Fail(400, "%s must be a positive integer", name)
	}
	return nil
}

// ---- 概況 ----

// Overview 追蹤中 repo 的概況(repo 資料、開著的 PR 含檢查、最近的 Actions)。
// refresh = true 要求重抓(同組織 10 秒內只有第一次生效);快照 60 秒內共用;額度不足時回舊快照
func (g *githubReader) Overview(ctx context.Context, p *model.Principal, org string, refresh bool) (*GHOverview, error) {
	tracked, s, err := g.authorize(ctx, p, org)
	if err != nil {
		return nil, err
	}
	now := g.deps.now()
	key := s.fp + "|" + ghTrackedKey(tracked)
	snap, have := g.snaps.Get(org, key)
	force := refresh && g.refresh.Allow(org, now)

	if have && g.rate.low(s.fp, now) {
		return g.stale(snap.Val, s.fp), nil
	}
	if have && !force && now.Sub(snap.At) < snapcache.SnapshotTTL {
		return g.withRate(snap.Val, s.fp, false), nil
	}
	v, err, _ := g.flight.Do(org+"|"+key, func() (any, error) {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ghFetchTimeout)
		defer cancel()
		return g.fetchOverview(fctx, s, tracked), nil
	})
	if err != nil {
		return nil, err
	}
	fresh := v.(GHOverview)
	if g.rate.blocked(s.fp, g.deps.now()) && have { // 抓到一半被限流:舊的完整快照比新的殘缺資料好
		return g.stale(snap.Val, s.fp), nil
	}
	g.snaps.Put(org, fresh, g.deps.now(), key)
	// 新抓的資料不算「舊的」;只有抓到一半就被限流、又沒有舊快照可換時才標 rateLimited(內容不完整)
	return g.withRate(fresh, s.fp, g.rate.blocked(s.fp, g.deps.now())), nil
}

func ghTrackedKey(tracked []string) string {
	l := make([]string, len(tracked))
	for i, t := range tracked {
		l[i] = strings.ToLower(t)
	}
	sort.Strings(l)
	return strings.Join(l, ",")
}

func (g *githubReader) withRate(v GHOverview, fp string, limited bool) *GHOverview {
	v.RateLimit, v.RateLimited = g.rate.info(fp), limited
	return &v
}

func (g *githubReader) stale(v GHOverview, fp string) *GHOverview { return g.withRate(v, fp, true) }

// fetchOverview 逐個追蹤中的 repo 抓(同時最多 ghOverviewJobs 個),順序照追蹤清單;單一 repo 失敗只記在那個 repo 的 Error
func (g *githubReader) fetchOverview(ctx context.Context, s *ghSession, tracked []string) GHOverview {
	reports := make([]GHRepoReport, len(tracked))
	var wg sync.WaitGroup
	for i, repo := range tracked {
		wg.Add(1)
		g.fetchSem <- struct{}{}
		go func() {
			defer func() { <-g.fetchSem; wg.Done() }()
			reports[i] = g.fetchRepo(ctx, s, repo)
		}()
	}
	wg.Wait()
	at := model.Time{Time: g.deps.now().UTC().Truncate(time.Second)}
	return GHOverview{FetchedAt: &at, Repos: reports}
}

func (g *githubReader) fetchRepo(ctx context.Context, s *ghSession, repo string) GHRepoReport {
	rep := GHRepoReport{Repo: repo, OpenPulls: []GHPull{}, RecentRuns: []GHRun{}}
	p := ghRepoPath(repo)
	obj, err := s.get(ctx, p)
	if err != nil {
		rep.Error = ghErrMsg(err)
		return rep
	}
	info := GHParseRepo(ghMap(obj))
	pullsObj, err := s.get(ctx, p+"/pulls?state=open&per_page=50")
	if err != nil {
		rep.Error = ghErrMsg(err)
		return rep
	}
	runsObj, err := s.get(ctx, p+"/actions/runs?per_page=30")
	if err != nil {
		rep.Error = ghErrMsg(err)
		return rep
	}
	rep.Info = &info
	for _, d := range ghMaps(pullsObj) {
		rep.OpenPulls = append(rep.OpenPulls, GHParsePull(d, repo))
	}
	s.attachChecks(ctx, p, rep.OpenPulls)
	for _, d := range ghMaps(ghMap(runsObj)["workflow_runs"]) {
		run := ghWithDerived(GHParseRun(d, repo))
		rep.RecentRuns = append(rep.RecentRuns, run)
		if run.IsFailure() {
			rep.FailedRuns++
		}
	}
	return rep
}

// attachChecks 每個 PR 補上 head commit 的檢查統計;讀不到的略過(那個 PR 沒有 checks 欄位)
func (s *ghSession) attachChecks(ctx context.Context, repoPath string, pulls []GHPull) {
	for i := range pulls {
		if pulls[i].HeadSHA == "" {
			continue
		}
		if o, err := s.get(ctx, repoPath+"/commits/"+url.PathEscape(pulls[i].HeadSHA)+"/check-runs?per_page=100"); err == nil {
			c := GHParseChecks(o)
			pulls[i].Checks = &c
		}
	}
}

// ---- 執行紀錄 ----

var (
	ghStatusRe       = regexp.MustCompile(`^[a-z_]{1,32}$`)
	ghWorkflowFileRe = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,100}\.ya?ml$`)
)

// Runs 一個 repo 的 Actions 執行紀錄(新到舊)
func (g *githubReader) Runs(ctx context.Context, p *model.Principal, org string, q GHRunsQuery) (*GHRunList, error) {
	repo, s, err := g.repoSession(ctx, p, org, q.Repo)
	if err != nil {
		return nil, err
	}
	path, byName, err := ghRunsPath(repo, q)
	if err != nil {
		return nil, err
	}
	obj, err := s.get(ctx, path)
	if err != nil {
		return nil, err
	}
	m := ghMap(obj)
	runs := []GHRun{}
	for _, d := range ghMaps(m["workflow_runs"]) {
		run := ghWithDerived(GHParseRun(d, repo))
		if byName == "" || strings.EqualFold(run.Workflow, byName) {
			runs = append(runs, run)
		}
	}
	total := ghInt(m["total_count"])
	if byName != "" { // 依名稱是在這一頁裡篩的:總數只能算篩完的
		total = len(runs)
	}
	limit := ghClampLimit(q.Limit)
	if len(runs) > limit {
		runs = runs[:limit]
	}
	return &GHRunList{Repo: repo, Total: total, Runs: runs}, nil
}

func ghClampLimit(n int) int { return clampOr(n, ghDefaultRuns, 1, ghMaxRunsLimit) }

// ghRunsPath 組執行紀錄的路徑。workflow 是檔名(ci.yml)就用該 workflow 的端點;是名稱就多抓一頁(100 筆)再依名稱篩(byName 回傳名稱)
func ghRunsPath(repo string, q GHRunsQuery) (path, byName string, err error) {
	per := ghClampLimit(q.Limit)
	base := ghRepoPath(repo) + "/actions/runs"
	if w := strings.TrimSpace(q.Workflow); w != "" {
		if ghWorkflowFileRe.MatchString(w) {
			base = ghRepoPath(repo) + "/actions/workflows/" + url.PathEscape(w) + "/runs"
		} else {
			byName, per = w, ghMaxRunsLimit
		}
	}
	v := url.Values{"per_page": {fmt.Sprint(per)}}
	if q.Branch != "" {
		v.Set("branch", q.Branch)
	}
	if q.Status != "" {
		if !ghStatusRe.MatchString(q.Status) {
			return "", "", service.Fail(400, "status must be a GitHub run status such as completed, in_progress, queued, success or failure")
		}
		v.Set("status", q.Status)
	}
	return base + "?" + v.Encode(), byName, nil
}

// Run 一次執行(含全部工作與失敗的步驟)
func (g *githubReader) Run(ctx context.Context, p *model.Principal, org, repo string, id int) (*GHRunDetail, error) {
	if err := ghPositive("run id", id); err != nil {
		return nil, err
	}
	repo, s, err := g.repoSession(ctx, p, org, repo)
	if err != nil {
		return nil, err
	}
	obj, err := s.get(ctx, fmt.Sprintf("%s/actions/runs/%d", ghRepoPath(repo), id))
	if err != nil {
		return nil, err
	}
	d := ghMap(obj)
	if d == nil {
		return nil, service.Fail(502, "GitHub returned an unexpected response")
	}
	jobs, err := s.jobs(ctx, repo, id)
	if err != nil {
		return nil, err
	}
	return &GHRunDetail{Run: ghWithDerived(GHParseRun(d, repo)), Jobs: jobs, FailedSteps: ghFailedSteps(jobs)}, nil
}

func ghFailedSteps(jobs []GHJob) []string {
	out := []string{}
	for _, j := range jobs {
		if !ghBad(j.Status, j.Conclusion) {
			continue
		}
		for _, st := range j.Steps {
			if ghBad(st.Status, st.Conclusion) {
				out = append(out, j.Name+" › "+st.Name)
			}
		}
	}
	return out
}

// RunJobs 一次執行的工作(含步驟)
func (g *githubReader) RunJobs(ctx context.Context, p *model.Principal, org, repo string, run int) ([]GHJob, error) {
	if err := ghPositive("run id", run); err != nil {
		return nil, err
	}
	repo, s, err := g.repoSession(ctx, p, org, repo)
	if err != nil {
		return nil, err
	}
	return s.jobs(ctx, repo, run)
}

func (s *ghSession) jobs(ctx context.Context, repo string, run int) ([]GHJob, error) {
	obj, err := s.get(ctx, fmt.Sprintf("%s/actions/runs/%d/jobs?per_page=50", ghRepoPath(repo), run))
	if err != nil {
		return nil, err
	}
	jobs := []GHJob{}
	for _, d := range ghMaps(ghMap(obj)["jobs"]) {
		jobs = append(jobs, GHParseJob(d))
	}
	return jobs, nil
}

// ---- job log ----

// JobLog 一個 job 的 log 最後 lines 行(預設 120,最多 500)。GitHub 把下載轉址到暫時的網址(別的主機,不帶憑證);
// 輸出先去掉控制字元、遮蔽機密(含這個組織的 token 本身)
func (g *githubReader) JobLog(ctx context.Context, p *model.Principal, org, repo string, job, lines int) (*GHJobLog, error) {
	if err := ghPositive("job id", job); err != nil {
		return nil, err
	}
	lines = clampOr(lines, ghDefaultLogLine, 1, ghMaxLogLines)
	repo, s, err := g.repoSession(ctx, p, org, repo)
	if err != nil {
		return nil, err
	}
	text, err := s.getText(ctx, fmt.Sprintf("%s/actions/jobs/%d/logs", ghRepoPath(repo), job))
	if err != nil {
		return nil, err
	}
	return &GHJobLog{Repo: repo, Job: job, Lines: lines, Tail: ghLogTail(text, lines, s.secret)}, nil
}

// ghLogTail 最後 n 行;先取尾巴再清理(log 可能很大),遮蔽 secret 與常見機密格式
func ghLogTail(text string, n int, secret string) string {
	return maskLog(redact.StripControl(tailLines(text, n), true), secret)
}

// ---- PR 詳情 ----

// Pull 一個 PR 的詳情:內容、檢查、改動的檔案(最多 100 個)
func (g *githubReader) Pull(ctx context.Context, p *model.Principal, org, repo string, number int) (*GHPullDetail, error) {
	if err := ghPositive("pull request number", number); err != nil {
		return nil, err
	}
	repo, s, err := g.repoSession(ctx, p, org, repo)
	if err != nil {
		return nil, err
	}
	rp := ghRepoPath(repo)
	pp := fmt.Sprintf("%s/pulls/%d", rp, number)
	obj, err := s.get(ctx, pp)
	if err != nil {
		return nil, err
	}
	d := ghMap(obj)
	if d == nil {
		return nil, service.Fail(502, "GitHub returned an unexpected response")
	}
	filesObj, err := s.get(ctx, pp+"/files?per_page=100")
	if err != nil {
		return nil, err
	}
	pulls := []GHPull{GHParsePull(d, repo)}
	s.attachChecks(ctx, rp, pulls)
	files := []GHFile{}
	for _, f := range ghMaps(filesObj) {
		files = append(files, GHParseFile(f))
	}
	changed := len(files)
	if n, ok := ghNum(d["changed_files"]); ok {
		changed = int(n)
	}
	return &GHPullDetail{Pull: pulls[0], Body: ghStr(d["body"]), Additions: ghInt(d["additions"]), Deletions: ghInt(d["deletions"]),
		ChangedFiles: changed, MergeableState: ghStr(d["mergeable_state"]), Files: files}, nil
}

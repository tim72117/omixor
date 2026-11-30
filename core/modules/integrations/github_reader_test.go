package integrations

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"omixor-core/egress"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/service"
)

var bg = context.Background()

func ghMustOverview(t *testing.T, e *ghEnv, refresh bool) *GHOverview {
	t.Helper()
	v, err := e.r.Overview(bg, e.member, ghTestOrg, refresh)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func ghCode(err error) int {
	if err == nil {
		return 0
	}
	return service.Code(err)
}

// ---- 搬來的測試(console 的 tools_github_test.go,意圖不變,改成 service 層的 API) ----

// 概況:repo 資料、開著的 PR(含檢查統計)、最近的 Actions(含狀態與時間長度);(原 TestGHRefreshReadsPullsChecksAndRuns、TestGHMCPToolsAreReadOnlyAndWork 的 github 工具)
func TestGitHubOverviewReadsPullsChecksAndRuns(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	v := ghMustOverview(t, e, true)
	if len(v.Repos) != 1 || v.FetchedAt == nil || v.RateLimited {
		t.Fatalf("%+v", v)
	}
	rep := v.Repos[0]
	if rep.Repo != ghTestRepo || rep.Error != "" || rep.Info == nil || rep.Info.DefaultBranch != "main" || rep.Info.Stars != 3 || rep.Info.ID != ghTestRepo {
		t.Fatalf("%+v", rep)
	}
	if len(rep.OpenPulls) != 1 {
		t.Fatalf("%+v", rep.OpenPulls)
	}
	pr := rep.OpenPulls[0]
	if pr.Number != 12 || pr.Author != "tim72117" || pr.Branch != "feat/kids" || pr.Checks == nil ||
		*pr.Checks != (GHChecks{Total: 3, Success: 1, Failure: 1, Pending: 1}) || pr.Checks.State() != "failure" {
		t.Fatalf("%+v", pr)
	}
	if len(rep.RecentRuns) != 2 || rep.FailedRuns != 1 {
		t.Fatalf("%+v", rep.RecentRuns)
	}
	first := rep.RecentRuns[0]
	if first.State != "success" || first.DurationSeconds == nil || *first.DurationSeconds != 591 || first.ID != 42863301165 {
		t.Fatalf("%+v", first)
	}
	if rl := v.RateLimit; rl == nil || rl.Limit != 5000 || rl.Remaining != 4990 {
		t.Fatalf("rateLimit %+v", rl)
	}
	// 只送 GET、都帶憑證
	for _, r := range e.fake.requests() {
		if r.Method != "GET" || r.Auth != "Bearer "+ghTestToken {
			t.Fatalf("只讀:%+v", r)
		}
	}
}

// 憑證被 GitHub 拒絕:每個 repo 有固定句子的錯誤,不含 token 與上游內容;(原 TestGHBadTokenShowsError)
func TestGitHubBadTokenShowsError(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	e.tokens.m[ghTestOrg+"/github"] = "wrong-token"
	v := ghMustOverview(t, e, true)
	rep := v.Repos[0]
	if rep.Info != nil || !strings.Contains(rep.Error, "rejected the credential") {
		t.Fatalf("%+v", rep)
	}
	if s := ghJSON(t, v); strings.Contains(s, "wrong-token") || strings.Contains(s, "Bad credentials") {
		t.Fatalf("洩漏:%s", s)
	}
}

// 追蹤的 repo 在 GitHub 找不到(沒權限):只那個 repo 有錯誤,其他照常;(原 TestGHMissingRepoIsReportedPerRepo)
func TestGitHubMissingRepoIsReportedPerRepo(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	*e.repos = []string{"someone/private-thing", ghTestRepo}
	v := ghMustOverview(t, e, true)
	if len(v.Repos) != 2 || v.Repos[0].Repo != "someone/private-thing" || !strings.Contains(v.Repos[0].Error, "not found") ||
		v.Repos[1].Error != "" || v.Repos[1].Info == nil {
		t.Fatalf("%+v", v.Repos)
	}
}

// 條件請求:第二輪帶 If-None-Match,GitHub 回 304 就沿用上次內容,結果一樣;(原 TestGHRefreshUsesETags)
func TestGitHubOverviewUsesETags(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	first := ghMustOverview(t, e, false)
	for _, r := range e.fake.requests() {
		if r.IfNoneMatch != "" {
			t.Fatalf("第一輪不該帶 If-None-Match:%+v", r)
		}
	}
	n := e.fake.count()
	e.clock.Advance(2 * time.Minute) // 過了快照有效期,重抓
	second := ghMustOverview(t, e, false)
	reqs := e.fake.requests()[n:]
	if len(reqs) != n {
		t.Fatalf("第二輪請求數要和第一輪一樣:%d vs %d", len(reqs), n)
	}
	for _, r := range reqs {
		if r.IfNoneMatch == "" {
			t.Fatalf("第二輪每個請求都要帶 If-None-Match:%+v", r)
		}
	}
	a, b := first.Repos[0], second.Repos[0]
	if b.Error != "" || len(b.OpenPulls) != 1 || len(b.RecentRuns) != 2 || *b.OpenPulls[0].Checks != *a.OpenPulls[0].Checks || b.Info.DefaultBranch != "main" {
		t.Fatalf("304 要沿用上次的內容:%+v", b)
	}
}

// 執行紀錄篩選(branch、status、workflow、limit)、單次執行含工作與失敗步驟、PR 詳情;(原 TestGHMCPToolsAreReadOnlyAndWork 的 github_runs、github_run、github_pull)
func TestGitHubRunsRunPullServices(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	runs, err := e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: ghTestRepo, Status: "failure", Branch: "feat/kids"})
	if err != nil || len(runs.Runs) != 1 || runs.Runs[0].ID != 7 || runs.Total != 132 || runs.Repo != ghTestRepo || runs.Runs[0].State != "failure" {
		t.Fatalf("%+v %v", runs, err)
	}
	if r, _ := e.fake.find("/actions/runs?"); !strings.Contains(r.URI, "branch=feat%2Fkids") || !strings.Contains(r.URI, "per_page=20") || !strings.Contains(r.URI, "status=failure") {
		t.Fatal(r.URI)
	}
	// limit 夾在 1–100
	if _, err := e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: ghTestRepo, Limit: 9999}); err != nil {
		t.Fatal(err)
	}
	if r, _ := e.fake.find("per_page=100"); r.URI == "" {
		t.Fatal("limit 最多 100")
	}
	if _, err := e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: ghTestRepo, Status: "x&y=1"}); ghCode(err) != 400 {
		t.Fatalf("status 格式要擋:%v", err)
	}

	d, err := e.r.Run(bg, e.member, ghTestOrg, ghTestRepo, 7)
	if err != nil || len(d.FailedSteps) != 1 || d.FailedSteps[0] != "test / test › go test ./..." || d.Run.State != "failure" || len(d.Jobs) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err := e.r.Run(bg, e.member, ghTestOrg, ghTestRepo, 0); ghCode(err) != 400 {
		t.Fatalf("要給 id:%v", err)
	}

	pull, err := e.r.Pull(bg, e.member, ghTestOrg, ghTestRepo, 12)
	if err != nil || pull.ChangedFiles != 1 || pull.Files[0].Filename != "web/src/routes.tsx" || pull.Pull.Checks == nil || pull.Pull.Checks.Failure != 1 ||
		pull.Additions != 40 || pull.MergeableState != "clean" {
		t.Fatalf("%+v %v", pull, err)
	}
	if _, err := e.r.Pull(bg, e.member, ghTestOrg, ghTestRepo, 0); ghCode(err) != 400 {
		t.Fatalf("要給 number:%v", err)
	}
	if _, err := e.r.Pull(bg, e.member, ghTestOrg, ghTestRepo, 99); ghCode(err) != 404 || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("404:%v", err)
	}
	for _, r := range e.fake.requests() {
		if r.Method != "GET" {
			t.Fatalf("只讀:%+v", r)
		}
	}
}

// workflow 篩選:檔名走該 workflow 的端點;名稱在一頁(100 筆)裡依名稱篩,total 是篩完的筆數
func TestGitHubRunsWorkflowFilter(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	if _, err := e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: ghTestRepo, Workflow: "ci.yml"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.fake.find("/actions/workflows/ci.yml/runs?"); !ok {
		t.Fatalf("%+v", e.fake.requests())
	}
	got, err := e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: ghTestRepo, Workflow: "deploy to cloud run"})
	if err != nil || len(got.Runs) != 1 || got.Runs[0].Workflow != "Deploy to Cloud Run" || got.Total != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if r, _ := e.fake.find("name"); r.URI != "" {
		t.Fatal("名稱不該送到 GitHub")
	}
}

// 工作列表;job log 最後幾行:預設 120、最多 500;(原 github_run 的 log 部分)
func TestGitHubJobsAndLogTail(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	jobs, err := e.r.RunJobs(bg, e.member, ghTestOrg, ghTestRepo, 7)
	if err != nil || len(jobs) != 1 || jobs[0].ID != 99 || len(jobs[0].Steps) != 2 {
		t.Fatalf("%+v %v", jobs, err)
	}
	lg, err := e.r.JobLog(bg, e.member, ghTestOrg, ghTestRepo, 99, 5)
	if err != nil || lg.Lines != 5 || lg.Tail != "line 596\nline 597\nline 598\nline 599\nline 600" {
		t.Fatalf("%+v %v", lg, err)
	}
	lg, _ = e.r.JobLog(bg, e.member, ghTestOrg, ghTestRepo, 99, 0)
	if lg.Lines != 120 || strings.Count(lg.Tail, "\n") != 119 {
		t.Fatalf("預設 120 行:%d", strings.Count(lg.Tail, "\n")+1)
	}
	lg, _ = e.r.JobLog(bg, e.member, ghTestOrg, ghTestRepo, 99, 100000)
	if lg.Lines != 500 || strings.Count(lg.Tail, "\n") != 499 || !strings.HasSuffix(lg.Tail, "line 600") {
		t.Fatalf("最多 500 行:%d", strings.Count(lg.Tail, "\n")+1)
	}
}

// ---- 新的測試 ----

// log 轉址到另一個主機:第二跳沒有 Authorization(假的 log 主機看到就回 403);轉址到沒列出的主機被擋,錯誤是固定句子
func TestGitHubLogRedirectDropsAuthorizationAndBlocksOtherHosts(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	if _, err := e.r.JobLog(bg, e.member, ghTestOrg, ghTestRepo, 99, 3); err != nil {
		t.Fatal(err)
	}
	var hops []ghFakeReq
	for _, r := range e.fake.requests() {
		if strings.Contains(r.URI, "/logs") || r.Host == "pipelines.actions.githubusercontent.com" {
			hops = append(hops, r)
		}
	}
	if len(hops) != 2 || hops[0].Host != "api.github.com" || hops[0].Auth == "" || hops[1].Host != "pipelines.actions.githubusercontent.com" || hops[1].Auth != "" {
		t.Fatalf("%+v", hops)
	}

	evil := newGHEnv(t, func(r *http.Request) *http.Response {
		if r.URL.Host == "api.github.com" {
			return fakeResp(302, map[string]string{"Location": "https://evil.example.com/steal?x=" + ghTestToken}, nil)
		}
		t.Errorf("不該連到 %s", r.URL.Host)
		return fakeResp(500, nil, nil)
	})
	_, err := evil.r.JobLog(bg, evil.member, ghTestOrg, ghTestRepo, 99, 3)
	if err == nil || !errors.Is(err, egress.ErrRedirectBlocked) && !strings.Contains(err.Error(), "redirected to a host that is not allowed") {
		t.Fatalf("要擋:%v", err)
	}
	if strings.Contains(err.Error(), ghTestToken) || strings.Contains(err.Error(), "evil.example.com") {
		t.Fatalf("錯誤洩漏:%v", err)
	}
}

// job log 的機密遮蔽:token 本身、Authorization 行、常見前綴 token、key=value、控制字元(ANSI);行數上限
func TestGitHubLogRedaction(t *testing.T) {
	logText := strings.Join([]string{
		"2026-11-10T16:00:00Z \x1b[31mstarting\x1b[0m",
		"using token " + ghTestToken + " now",
		"Authorization: Bearer abcdef123456",
		"push ghp_abcdefghijklmnopqrstuvwxyz0123456789 failed",
		"password=hunter2hunter2",
		"normal line",
	}, "\n")
	e := newGHEnv(t, func(r *http.Request) *http.Response {
		if strings.HasSuffix(r.URL.Path, "/logs") {
			return fakeResp(200, nil, []byte(logText))
		}
		return ghFakeGitHub(r)
	})
	lg, err := e.r.JobLog(bg, e.member, ghTestOrg, ghTestRepo, 99, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{ghTestToken, "abcdef123456", "ghp_abcdef", "hunter2hunter2", "\x1b"} {
		if strings.Contains(lg.Tail, leak) {
			t.Errorf("log 洩漏 %q:\n%s", leak, lg.Tail)
		}
	}
	if !strings.Contains(lg.Tail, "normal line") || !strings.Contains(lg.Tail, "starting") {
		t.Errorf("正常內容要保留:\n%s", lg.Tail)
	}
}

// 追蹤清單以外的 repo 一律 403(不連 GitHub);格式不對 400;大小寫不分,用追蹤清單的寫法
func TestGitHubUntrackedRepoIsForbidden(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	other := "someone/else"
	calls := map[string]func() error{
		"runs": func() error { _, err := e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: other}); return err },
		"run":  func() error { _, err := e.r.Run(bg, e.member, ghTestOrg, other, 7); return err },
		"jobs": func() error { _, err := e.r.RunJobs(bg, e.member, ghTestOrg, other, 7); return err },
		"log":  func() error { _, err := e.r.JobLog(bg, e.member, ghTestOrg, other, 99, 5); return err },
		"pull": func() error { _, err := e.r.Pull(bg, e.member, ghTestOrg, other, 12); return err },
	}
	for name, f := range calls {
		if err := f(); ghCode(err) != 403 {
			t.Errorf("%s 沒追蹤的 repo 要 403:%v", name, err)
		}
	}
	if e.fake.count() != 0 {
		t.Fatalf("不該連 GitHub:%+v", e.fake.requests())
	}
	if _, err := e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: "not a repo"}); ghCode(err) != 400 {
		t.Fatalf("格式不對:%v", err)
	}
	if _, err := e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: "https://github.com/TIM72117/Evoleap.git"}); err != nil {
		t.Fatalf("網址與大小寫:%v", err)
	}
	if r := e.fake.requests()[0]; !strings.HasPrefix(r.URI, "/repos/"+ghTestRepo+"/") {
		t.Fatalf("要用追蹤清單的寫法:%s", r.URI)
	}
	*e.repos = []string{"a/.."} // 路徑跑掉的名稱
	if _, err := e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: "a/.."}); ghCode(err) != 400 {
		t.Fatalf("a/.. 要擋:%v", err)
	}
}

// 非成員:所有函式 403,不取憑證、不連 GitHub
func TestGitHubNonMemberIsForbidden(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	errs := []error{}
	_, err := e.r.Overview(bg, e.other, ghTestOrg, false)
	errs = append(errs, err)
	_, err = e.r.Runs(bg, e.other, ghTestOrg, GHRunsQuery{Repo: ghTestRepo})
	errs = append(errs, err)
	_, err = e.r.Run(bg, e.other, ghTestOrg, ghTestRepo, 7)
	errs = append(errs, err)
	_, err = e.r.RunJobs(bg, e.other, ghTestOrg, ghTestRepo, 7)
	errs = append(errs, err)
	_, err = e.r.JobLog(bg, e.other, ghTestOrg, ghTestRepo, 99, 5)
	errs = append(errs, err)
	_, err = e.r.Pull(bg, e.other, ghTestOrg, ghTestRepo, 12)
	errs = append(errs, err)
	_, err = e.r.Overview(bg, e.member, "o2", false) // 成員但不是這個組織
	errs = append(errs, err)
	for i, err := range errs {
		if ghCode(err) != 403 {
			t.Errorf("#%d 要 403:%v", i, err)
		}
	}
	if e.fake.count() != 0 || e.tokens.calls != 0 {
		t.Fatalf("不該取憑證或連 GitHub:%d %d", e.fake.count(), e.tokens.calls)
	}
}

// 沒設定 GitHub 憑證:404(ErrNoCredential),不連 GitHub
func TestGitHubNoCredential(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	delete(e.tokens.m, ghTestOrg+"/github")
	if _, err := e.r.Overview(bg, e.member, ghTestOrg, false); !errors.Is(err, ErrNoCredential) || ghCode(err) != 404 {
		t.Fatalf("%v", err)
	}
	if e.fake.count() != 0 {
		t.Fatal("不該連 GitHub")
	}
}

// 沒追蹤任何 repo:空概況,不連 GitHub
func TestGitHubOverviewNoTrackedRepos(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	*e.repos = nil
	v := ghMustOverview(t, e, true)
	if len(v.Repos) != 0 || v.FetchedAt == nil || e.fake.count() != 0 {
		t.Fatalf("%+v %d", v, e.fake.count())
	}
}

// token 不出現在任何回應或錯誤:上游錯誤內容回顯 token、500、非 JSON、連線失敗,每條路徑都掃
func TestGitHubTokenNeverLeaks(t *testing.T) {
	echo := func(status int) func(r *http.Request) *http.Response {
		return func(r *http.Request) *http.Response {
			return fakeResp(status, map[string]string{"X-Echo": ghTestToken}, []byte(`{"message":"bad `+ghTestToken+` Authorization: Bearer `+ghTestToken+`"}`))
		}
	}
	for _, status := range []int{200, 401, 403, 404, 500, 502} {
		e := newGHEnv(t, echo(status))
		var all []string
		v, err := e.r.Overview(bg, e.member, ghTestOrg, true)
		all = append(all, ghJSON(t, v), fmt.Sprint(err))
		_, err = e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: ghTestRepo})
		all = append(all, fmt.Sprint(err))
		_, err = e.r.Pull(bg, e.member, ghTestOrg, ghTestRepo, 1)
		all = append(all, fmt.Sprint(err))
		_, err = e.r.JobLog(bg, e.member, ghTestOrg, ghTestRepo, 1, 5)
		all = append(all, fmt.Sprint(err))
		for _, s := range all {
			if strings.Contains(s, ghTestToken) || strings.Contains(s, "Bearer") {
				t.Errorf("status %d 洩漏:%s", status, s)
			}
		}
	}
	// 連不上:錯誤是固定句子
	e := newGHEnv(t, ghFakeGitHub)
	e.r.deps.API = failDoer{errors.New("dial tcp 10.0.0.1:443: token=" + ghTestToken)}
	v, _ := e.r.Overview(bg, e.member, ghTestOrg, true)
	if s := ghJSON(t, v); strings.Contains(s, ghTestToken) || strings.Contains(s, "10.0.0.1") {
		t.Fatalf("連線錯誤洩漏:%s", s)
	}
}

// 額度快用完(剩不到 10%):有舊快照就回舊的並標 rateLimited,不再打 GitHub(即使 refresh);額度恢復(過了重置時間)後重抓
func TestGitHubLowRateLimitServesStale(t *testing.T) {
	low := false
	reset := time.Date(2026, 11, 28, 13, 0, 0, 0, time.UTC)
	e := newGHEnv(t, func(r *http.Request) *http.Response {
		resp := ghFakeGitHub(r)
		if low {
			resp.Header.Set("X-RateLimit-Remaining", "100") // 100 / 5000 = 2%
			resp.Header.Set("X-RateLimit-Reset", fmt.Sprint(reset.Unix()))
		}
		return resp
	})
	if v := ghMustOverview(t, e, false); v.RateLimited {
		t.Fatal("一開始不該限流")
	}
	low = true
	e.clock.Advance(2 * time.Minute)
	if v := ghMustOverview(t, e, false); v.RateLimited { // 這一輪抓的時候才知道額度低;這輪的資料是新的
		t.Fatalf("這輪還是新資料:%+v", v)
	}
	n := e.fake.count()
	e.clock.Advance(2 * time.Minute)
	v := ghMustOverview(t, e, true)
	if !v.RateLimited || e.fake.count() != n || v.RateLimit == nil || v.RateLimit.Remaining != 100 || v.FetchedAt == nil || len(v.Repos) != 1 || v.Repos[0].Info == nil {
		t.Fatalf("要回舊快照且不連 GitHub:%+v 請求 %d→%d", v, n, e.fake.count())
	}
	e.clock.Advance(time.Hour) // 過了重置時間
	low = false
	if v := ghMustOverview(t, e, false); v.RateLimited || e.fake.count() == n {
		t.Fatalf("重置後要重抓:%+v", v)
	}
}

// 被 GitHub 限流(403 + remaining 0):有舊快照回舊的並標 rateLimited;沒有快照時 repo 錯誤是限流句子;限流期間不再打 GitHub
func TestGitHubRateLimitedByUpstream(t *testing.T) {
	limited := false
	reset := time.Date(2026, 11, 28, 12, 30, 0, 0, time.UTC)
	e := newGHEnv(t, func(r *http.Request) *http.Response {
		if limited {
			return fakeJSONResp(403, map[string]string{"X-RateLimit-Limit": "5000", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": fmt.Sprint(reset.Unix())},
				map[string]any{"message": "API rate limit exceeded"})
		}
		return ghFakeGitHub(r)
	})
	good := ghMustOverview(t, e, false)
	limited = true
	e.clock.Advance(2 * time.Minute)
	v := ghMustOverview(t, e, false)
	if !v.RateLimited || v.FetchedAt == nil || !v.FetchedAt.Equal(good.FetchedAt.Time) || v.Repos[0].Info == nil {
		t.Fatalf("要回舊快照:%+v", v)
	}
	n := e.fake.count()
	if _, err := e.r.Runs(bg, e.member, ghTestOrg, GHRunsQuery{Repo: ghTestRepo}); !errors.Is(err, errGHRateLimited) || ghCode(err) != 429 {
		t.Fatalf("限流期間要 429:%v", err)
	}
	if e.fake.count() != n {
		t.Fatal("限流期間不該再打 GitHub")
	}
	// 沒有快照:全新的 reader
	e2 := newGHEnv(t, func(r *http.Request) *http.Response {
		return fakeJSONResp(429, nil, map[string]any{"message": "slow down"})
	})
	v2 := ghMustOverview(t, e2, false)
	if !strings.Contains(v2.Repos[0].Error, "rate limit") || !v2.RateLimited {
		t.Fatalf("%+v", v2.Repos[0])
	}
}

// 概況快照 60 秒內共用;refresh 每個組織 10 秒最多生效一次(之後的 refresh 當一般讀取)
func TestGitHubSnapshotTTLAndRefreshThrottle(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	ghMustOverview(t, e, false)
	n := e.fake.count()
	if n == 0 {
		t.Fatal("第一次要抓")
	}
	e.clock.Advance(30 * time.Second)
	ghMustOverview(t, e, false)
	if e.fake.count() != n {
		t.Fatal("60 秒內不該重抓")
	}
	// 第一次 refresh 生效
	ghMustOverview(t, e, true)
	n2 := e.fake.count()
	if n2 == n {
		t.Fatal("refresh 要重抓")
	}
	// 10 秒內的 refresh 被節流:回快照
	e.clock.Advance(5 * time.Second)
	ghMustOverview(t, e, true)
	if e.fake.count() != n2 {
		t.Fatal("10 秒內的 refresh 要節流")
	}
	// 滿 10 秒又生效
	e.clock.Advance(6 * time.Second)
	ghMustOverview(t, e, true)
	if e.fake.count() == n2 {
		t.Fatal("滿 10 秒的 refresh 要生效")
	}
	// 超過 60 秒不用 refresh 也重抓
	n3 := e.fake.count()
	e.clock.Advance(61 * time.Second)
	ghMustOverview(t, e, false)
	if e.fake.count() == n3 {
		t.Fatal("快照過期要重抓")
	}
	// 追蹤清單變了:快照不能沿用
	n4 := e.fake.count()
	*e.repos = []string{ghTestRepo, "a/b"}
	v := ghMustOverview(t, e, false)
	if e.fake.count() == n4 || len(v.Repos) != 2 {
		t.Fatalf("清單變了要重抓:%+v", v)
	}
}

// 換憑證:快照與 ETag 快取都不沿用(key 含憑證指紋),舊憑證看過的內容不會給新憑證
func TestGitHubCacheKeyedByCredential(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	ghMustOverview(t, e, false)
	e.tokens.m[ghTestOrg+"/github"] = "another-token"
	n := e.fake.count()
	v := ghMustOverview(t, e, false)
	if e.fake.count() == n || v.Repos[0].Error == "" {
		t.Fatalf("換憑證要重抓,而且新憑證被 GitHub 拒絕時不能看到舊內容:%+v", v.Repos[0])
	}
	for _, r := range e.fake.requests()[n:] {
		if r.IfNoneMatch != "" {
			t.Fatalf("新憑證不該帶舊憑證的 ETag:%+v", r)
		}
	}
}

// 同時多個概況請求只抓一次(singleflight);GitHub 回應被擋住時其他請求都在等
func TestGitHubOverviewSingleflight(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	started := make(chan struct{})
	e := newGHEnv(t, func(r *http.Request) *http.Response {
		once.Do(func() { close(started) })
		<-release
		return ghFakeGitHub(r)
	})
	const callers = 8
	var wg sync.WaitGroup
	results := make([]*GHOverview, callers)
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := e.r.Overview(bg, e.member, ghTestOrg, true)
			if err != nil {
				t.Error(err)
			}
			results[i] = v
		}()
	}
	<-started
	time.Sleep(50 * time.Millisecond) // 讓其他呼叫都進到等待
	close(release)
	wg.Wait()
	// 一次完整概況 = repo、pulls、runs、check-runs 共 4 個請求
	if got := e.fake.count(); got != 4 {
		t.Fatalf("同時的請求要合併成一次:上游 %d 個請求", got)
	}
	for i, v := range results {
		if v == nil || len(v.Repos) != 1 || v.Repos[0].Info == nil {
			t.Fatalf("#%d %+v", i, v)
		}
	}
}

package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"omixor-core/egress"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/httperr"
	"omixor-core/model"
)

// ---- 從 console/internal/modules/integrations/gitlab_test.go 搬來(改成 core 的函式,斷言意圖不變) ----

// 對應 console 的 TestGLNormalize:專案寫法、網址、API 路徑編碼、紀錄清理
func TestGitLabNormalizeAndCleanTrace(t *testing.T) {
	for in, want := range map[string]string{"web/shop": "web/shop", " https://gitlab.corp.test/web/sub/shop.git ": "web/sub/shop",
		"https://gitlab.corp.test/web/shop/-/merge_requests/3": "web/shop", "git@gitlab.corp.test:web/shop.git": "web/shop", "42": "42",
		"shop": "", "web/sh op": "", "0": "", "web/shop?x=1": ""} {
		got, ok := NormalizeGitLabProject(in, "https://gitlab.corp.test")
		if got != want || ok != (want != "") {
			t.Errorf("%q → %q %v,要 %q", in, got, ok, want)
		}
	}
	for in, want := range map[string]string{"https://gitlab.corp.test/": "https://gitlab.corp.test", "https://g.test/gitlab/api/v4": "https://g.test/gitlab"} {
		if got, ok := NormalizeGitLabBaseURL(in); !ok || got != want {
			t.Errorf("%s → %s %v", in, got, ok)
		}
	}
	for _, bad := range []string{"https://user:pw@gitlab.corp.test", "gitlab.corp.test"} {
		if _, ok := NormalizeGitLabBaseURL(bad); ok {
			t.Errorf("%s 要擋", bad)
		}
	}
	if glProjectPath("web/sub/shop") != "/api/v4/projects/web%2Fsub%2Fshop" {
		t.Error(glProjectPath("web/sub/shop"))
	}
	if got := glCleanTrace("section_start:1:x\r\x1b[0K\x1b[32;1m$ make\x1b[0;m\nA 1%\rA 100%\r\n"); got != "$ make\nA 100%\n" {
		t.Errorf("%q", got)
	}
}

// 對應 console 的 TestGLRefreshWithCAPaginationApprovalsAndPipelines(CA 的部分在 gitlab_tls_test.go)
func TestGitLabOverviewPaginationApprovalsPipelines(t *testing.T) {
	e := newGLEnv(t)
	ov, err := e.overview("acme", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Projects) != 1 || ov.Projects[0].Path != "web/shop" || ov.Projects[0].ID != 7 || ov.Projects[0].Key != "web/shop" {
		t.Fatalf("%+v", ov.Projects)
	}
	if ov.Errors["web/secret"] != "GitLab resource not found (check the name and the credential's access)" || len(ov.Errors) != 1 {
		t.Fatal(ov.Errors)
	}
	if len(ov.MRs) != 2 {
		t.Fatalf("分頁要讀完:%+v", ov.MRs)
	}
	mr := ov.MRs[1] // 依更新時間新的在前:MR 2 在前
	if ov.MRs[0].IID != 2 || !ov.MRs[0].Draft || mr.IID != 1 || mr.Author != "amy" || mr.SourceBranch != "feat/1" ||
		mr.Pipeline == nil || mr.Pipeline.Status != "failed" || mr.Approval == nil || mr.Approval.Left != 1 || strings.Join(mr.Approval.ApprovedBy, ",") != "lee" {
		t.Fatalf("%+v %+v", mr, mr.Approval)
	}
	if ov.MRs[0].Approval != nil {
		t.Fatal("讀不到核准時不填")
	}
	if len(ov.Pipelines) != 2 || ov.Pipelines[0].ID != 501 || ov.Pipelines[0].User != "tim" || *ov.Pipelines[0].Duration != 300 ||
		ov.Pipelines[0].Source != "push" || ov.Pipelines[0].Status != "failed" {
		t.Fatalf("%+v", ov.Pipelines)
	}
	// 專案路徑要編碼成 web%2Fshop;只送 GET;token 只送 gitlab.corp.test
	for _, r := range e.fake.reqs {
		if r.Method != "GET" || r.Host != glTestHost || strings.Contains(r.URL, "/projects/web/shop") || r.Auth != "Bearer "+glTestToken {
			t.Fatalf("%+v", r)
		}
	}
}

// 對應 console 的 TestGLJobsTraceAndMRDetail
func TestGitLabJobsTraceAndMRDetail(t *testing.T) {
	e := newGLEnv(t)
	ctx, p := context.Background(), glUser("acme")
	jl, err := e.r.Jobs(ctx, p, "acme", "web/shop", 501)
	if err != nil {
		t.Fatal(err)
	}
	if len(jl.Jobs) != 2 || jl.Jobs[0].ID != 900 || jl.Jobs[1].Stage != "test" || strings.Join(jl.Stages, ",") != "build,test" || jl.Jobs[1].FailureReason != "script_failure" {
		t.Fatalf("Link 分頁要讀完、依建立順序:%+v", jl)
	}
	if e.fake.count("evil.test") != 0 {
		t.Fatal("別的主機的下一頁不能跟")
	}
	lg, err := e.r.JobLog(ctx, p, "acme", "web/shop", 901, 10)
	if err != nil {
		t.Fatal(err)
	}
	ls := strings.Split(lg.Tail, "\n")
	if len(ls) != 10 || ls[0] != "line 23" || ls[8] != "Downloading 100%" || ls[9] != "ERROR: Job failed: exit code 1" || strings.Contains(lg.Tail, "\x1b") {
		t.Fatalf("%q", lg.Tail)
	}
	d, err := e.r.MR(ctx, p, "acme", "web/shop", 1)
	if err != nil {
		t.Fatal(err)
	}
	if d.Description != "## 改了什麼\n- 結帳" || len(d.Files) != 2 || d.Files[1].Status != "added" || d.Additions != 3 || d.Deletions != 1 ||
		d.ChangesCount != "2" || d.MR.Approval.Required != 2 || d.MR.Pipeline.ID != 501 {
		t.Fatalf("%+v", d)
	}
}

// 紀錄行數:不給 120,最少 10,最多 500(console 是 10–2000,core 收緊)
func TestGitLabTraceLinesClamp(t *testing.T) {
	for in, want := range map[int]int{0: 120, -5: 120, 3: 10, 120: 120, 500: 500, 9999: 500} {
		if got := glTraceLines(in); got != want {
			t.Errorf("%d → %d,要 %d", in, got, want)
		}
	}
	e := newGLEnv(t)
	e.fake.traceN = 700
	lg, err := e.r.JobLog(context.Background(), glUser("acme"), "acme", "web/shop", 901, 99999)
	if err != nil || len(strings.Split(lg.Tail, "\n")) != 500 {
		t.Fatalf("%d %v", len(strings.Split(lg.Tail, "\n")), err)
	}
}

// ---- 新的 ----

func TestGitLabDiffsFallBackToChanges(t *testing.T) {
	e := newGLEnv(t)
	e.fake.noDiffs = true
	d, err := e.r.MR(context.Background(), glUser("acme"), "acme", "web/shop", 1)
	if err != nil || len(d.Files) != 2 || d.Additions != 3 || e.fake.count("/merge_requests/1/changes") != 1 {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestGitLabAuthorization(t *testing.T) {
	e := newGLEnv(t)
	ctx := context.Background()
	// 沒追蹤的專案 403(即使 GitLab 上存在);不分大小寫、寫成網址仍算追蹤中
	if _, err := e.r.MR(ctx, glUser("acme"), "acme", "web/other", 1); httperr.Classify(err).Status != 403 {
		t.Fatalf("%v", err)
	}
	if e.fake.total() != 0 {
		t.Fatal("沒追蹤的專案不該送任何請求")
	}
	for _, ok := range []string{"WEB/Shop", "https://gitlab.corp.test/web/shop"} {
		if _, err := e.r.Jobs(ctx, glUser("acme"), "acme", ok, 501); err != nil {
			t.Fatalf("%s: %v", ok, err)
		}
	}
	if _, err := e.r.Jobs(ctx, glUser("acme"), "acme", "not a project", 501); httperr.Classify(err).Status != 400 {
		t.Fatal(err)
	}
	// 不是成員 403(概況與各查詢都一樣)
	if _, err := e.r.Overview(ctx, glUser("other"), "acme", false); httperr.Classify(err).Status != 403 {
		t.Fatal(err)
	}
	if _, err := e.r.JobLog(ctx, glUser("other"), "acme", "web/shop", 901, 10); httperr.Classify(err).Status != 403 {
		t.Fatal(err)
	}
	// 角色憑證 403(只有人類身分)
	agent := &model.Principal{User: model.User{ID: "u-acme"}, Agent: &model.AgentIdentity{Org: "acme", AgentID: "a1"}}
	if _, err := e.r.Overview(ctx, agent, "acme", false); httperr.Classify(err).Status != 403 {
		t.Fatal(err)
	}
}

func TestGitLabSettingsAndCredentialErrors(t *testing.T) {
	e := newGLEnv(t)
	ctx, p := context.Background(), glUser("acme")
	e.settings["acme"] = GitLabSettings{Projects: []string{"web/shop"}}
	if _, err := e.r.Overview(ctx, p, "acme", false); httperr.Classify(err).Status != 400 {
		t.Fatalf("沒設網址:%v", err)
	}
	e.settings["acme"] = GitLabSettings{BaseURL: "http://gitlab.corp.test", Projects: []string{"web/shop"}}
	if _, err := e.r.Overview(ctx, p, "acme", false); httperr.Classify(err).Status != 400 || e.fake.total() != 0 {
		t.Fatalf("http 要擋:%v", err)
	}
	e.settings["acme"] = GitLabSettings{BaseURL: "https://" + glTestHost, Projects: []string{"web/shop"}}
	delete(e.creds, "acme")
	if _, err := e.r.Overview(ctx, p, "acme", false); !errors.Is(err, ErrNoCredential) {
		t.Fatalf("沒憑證:%v", err)
	}
	e.creds["acme"] = "glpat-wrong"
	if _, err := e.r.Overview(ctx, p, "acme", false); err == nil || httperr.Classify(err).Status != 502 {
		t.Fatalf("token 被拒:%v", err)
	}
}

func TestGitLabOverviewCacheAndRefreshThrottle(t *testing.T) {
	e := newGLEnv(t)
	first, err := e.overview("acme", false)
	if err != nil || first.Cached {
		t.Fatalf("%v %+v", err, first.Cached)
	}
	n := e.fake.total()
	// 60 秒內不重讀;第 5 秒要求重新整理(< 10 秒)也只回快取
	e.advance(5 * time.Second)
	for _, refresh := range []bool{false, true} {
		ov, err := e.overview("acme", refresh)
		if err != nil || !ov.Cached || e.fake.total() != n {
			t.Fatalf("refresh=%v cached=%v requests=%d→%d err=%v", refresh, ov.Cached, n, e.fake.total(), err)
		}
	}
	// 隔滿 10 秒:重新整理會真的讀;不重新整理仍用快取(還沒到 60 秒)
	e.advance(6 * time.Second)
	if ov, _ := e.overview("acme", false); !ov.Cached || e.fake.total() != n {
		t.Fatal("60 秒內不重新整理要回快取")
	}
	ov, err := e.overview("acme", true)
	if err != nil || ov.Cached || e.fake.total() <= n {
		t.Fatalf("隔 10 秒的重新整理要真的讀:%v cached=%v", err, ov.Cached)
	}
	// 超過 60 秒自動重讀;追蹤清單變了快取作廢
	n = e.fake.total()
	e.advance(61 * time.Second)
	if ov, _ := e.overview("acme", false); ov.Cached || e.fake.total() <= n {
		t.Fatal("過期要重讀")
	}
	n = e.fake.total()
	e.settings["acme"] = GitLabSettings{BaseURL: "https://" + glTestHost, Projects: []string{"web/shop"}}
	if ov, _ := e.overview("acme", false); ov.Cached || e.fake.total() <= n || len(ov.Errors) != 0 {
		t.Fatalf("清單變了不能用舊快取:%+v", ov.Errors)
	}
}

// 組織各自快取:兩個組織同 token 同網址,清單不同,看到的不能混
func TestGitLabCacheIsPerOrg(t *testing.T) {
	e := newGLEnv(t)
	a, err := e.overview("acme", false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.overview("other", false)
	if err != nil || b.Cached || len(b.Projects) != 1 || b.Projects[0].Path != "web/other" || len(a.Projects) != 1 || a.Projects[0].Path != "web/shop" {
		t.Fatalf("%v %+v", err, b)
	}
}

func TestGitLabRateLimitServesStale(t *testing.T) {
	e := newGLEnv(t)
	// 沒有舊資料:限流就是錯誤(429)
	e.fake.set(func() { e.fake.limited, e.fake.retry = true, "30" })
	if _, err := e.overview("acme", false); httperr.Classify(err).Status != 429 {
		t.Fatalf("%v", err)
	}
	e.fake.set(func() { e.fake.limited = false })
	fresh, err := e.overview("acme", false)
	if err != nil || fresh.RateLimited {
		t.Fatal(err)
	}
	// 之後被限流:回舊資料 + rateLimited + 建議等待秒數;限流期間不再打 GitLab
	e.advance(70 * time.Second)
	e.fake.set(func() { e.fake.limited, e.fake.retry = true, "30" })
	n := e.fake.total()
	st, err := e.overview("acme", false)
	if err != nil || !st.RateLimited || !st.Cached || st.RetryAfterSeconds != 30 || len(st.Projects) != 1 || e.fake.total() != n+1 {
		t.Fatalf("%v %+v requests %d→%d", err, st, n, e.fake.total())
	}
	e.advance(10 * time.Second)
	st, err = e.overview("acme", true)
	if err != nil || !st.RateLimited || st.RetryAfterSeconds != 20 || e.fake.total() != n+1 {
		t.Fatalf("限流期間不該再送請求:%v %+v", err, st)
	}
	// 限流結束後恢復
	e.fake.set(func() { e.fake.limited = false })
	e.advance(25 * time.Second)
	ok, err := e.overview("acme", true)
	if err != nil || ok.RateLimited || ok.Cached {
		t.Fatalf("%v %+v", err, ok)
	}
}

func TestGitLabSingleflightDedupes(t *testing.T) {
	e := newGLEnv(t)
	gate := make(chan struct{})
	e.fake.set(func() { e.fake.gate = gate })
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.overview("acme", true)
			errs <- err
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for e.fake.count("/projects/web%2Fshop") == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // 讓其他請求都排進同一次讀取
	close(gate)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if c := e.fake.count("/api/v4/projects/web%2Fshop/pipelines?"); c != 1 {
		t.Fatalf("並行的請求要合併成一次讀取,pipelines 清單讀了 %d 次", c)
	}
}

// 轉址到別的主機(物件儲存)被 egress 擋下,不會送出請求,錯誤是固定句子
func TestGitLabTraceRedirectToOtherHostBlocked(t *testing.T) {
	e := newGLEnv(t)
	_, err := e.r.JobLog(context.Background(), glUser("acme"), "acme", "web/shop", 902, 10)
	if !errors.Is(err, egress.ErrRedirectBlocked) || e.fake.count("storage.corp.test") != 0 {
		t.Fatalf("%v", err)
	}
	if got := httperr.Classify(err).Msg; got != "the upstream service redirected to a host that is not allowed" {
		t.Fatal(got)
	}
}

func TestGitLabTraceRedaction(t *testing.T) {
	e := newGLEnv(t)
	body := "start\npassword=hunter2\nAuthorization: Bearer abcdef123456\ntoken leaked: " + glTestToken + "\naws AKIAABCDEFGHIJKLMNOP\nend"
	e.fake.set(func() { e.fake.traceN = 0 })
	e.r = newGitLabReader(withTransport(e.deps, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/trace") {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: nopBody(body), Request: r}, nil
		}
		return e.fake.RoundTrip(r)
	})))
	lg, err := e.r.JobLog(context.Background(), glUser("acme"), "acme", "web/shop", 901, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"hunter2", "abcdef123456", glTestToken, "AKIAABCDEFGHIJKLMNOP"} {
		if strings.Contains(lg.Tail, leak) {
			t.Errorf("紀錄漏了 %q:%s", leak, lg.Tail)
		}
	}
	if !strings.Contains(lg.Tail, "start") || !strings.Contains(lg.Tail, "end") {
		t.Fatal(lg.Tail)
	}
}

// 任何回應與錯誤都不含 token(包含上游 401 回顯 token 的內容)
func TestGitLabTokenNeverLeaks(t *testing.T) {
	e := newGLEnv(t)
	e.fake.badToken = glTestToken // 上游的錯誤內容會回顯 token
	ctx, p := context.Background(), glUser("acme")
	var all []string
	collect := func(v any, err error) {
		if v != nil {
			b, _ := json.Marshal(v)
			all = append(all, string(b))
		}
		if err != nil {
			in := httperr.Classify(err)
			all = append(all, err.Error(), in.Msg)
			if in.Cause != nil {
				all = append(all, in.Cause.Error())
			}
		}
	}
	collect(e.overview("acme", true))
	collect(e.r.Jobs(ctx, p, "acme", "web/shop", 501))
	collect(e.r.JobLog(ctx, p, "acme", "web/shop", 902, 10))
	collect(e.r.MR(ctx, p, "acme", "web/shop", 1))
	e.creds["acme"] = "glpat-WRONG-0000000000000000" // token 被拒;上游回顯的是 badToken(正確 token)
	collect(e.overview("acme", true))
	for _, s := range all {
		if strings.Contains(s, glTestToken) || strings.Contains(s, "glpat-WRONG") {
			t.Errorf("外洩:%s", s)
		}
	}
	if len(all) < 5 {
		t.Fatal("測試沒跑到東西")
	}
}

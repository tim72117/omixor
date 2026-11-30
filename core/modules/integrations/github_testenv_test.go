package integrations

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"net/http"
	"omixor-core/egress"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// GitHub reader 的測試環境:假的 GitHub(注入 egress 的 Transport)、假憑證來源、可調的時鐘。不需要資料庫、不連外。

const (
	ghTestToken = "gho_AbCdEfGh1234567890TESTTOKEN"
	ghTestRepo  = "tim72117/evoleap"
	ghTestOrg   = "o1"
)

// ghFakeReq 假 GitHub 收到的一次請求(只留測試要看的)
type ghFakeReq struct {
	Method, Host, URI, Auth, IfNoneMatch string
}

// ghFake 假的 GitHub:handler 依請求回應;記錄所有請求。實作 http.RoundTripper
type ghFake struct {
	mu      sync.Mutex
	reqs    []ghFakeReq
	handler func(r *http.Request) *http.Response
}

func (f *ghFake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, ghFakeReq{r.Method, r.URL.Host, r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("If-None-Match")})
	f.mu.Unlock()
	resp := f.handler(r)
	resp.Request = r
	return resp, nil
}

func (f *ghFake) requests() []ghFakeReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ghFakeReq{}, f.reqs...)
}

func (f *ghFake) count() int { return len(f.requests()) }

// find 第一個 URI 含 sub 的請求
func (f *ghFake) find(sub string) (ghFakeReq, bool) {
	for _, r := range f.requests() {
		if strings.Contains(r.URI, sub) {
			return r, true
		}
	}
	return ghFakeReq{}, false
}

// ghFakeTokens 假的憑證來源:org → token;沒有的回 ErrNoCredential
type ghFakeTokens struct {
	mu    sync.Mutex
	m     map[string]string
	calls int
}

func (f *ghFakeTokens) Token(_ context.Context, org, kind string) (Cred, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if tok, ok := f.m[org+"/"+kind]; ok {
		return Cred{Kind: kind, Method: "pat", Secret: tok}, nil
	}
	return Cred{}, ErrNoCredential
}

type ghEnv struct {
	r      *githubReader
	fake   *ghFake
	clock  *testClock
	tokens *ghFakeTokens
	member *model.Principal // o1 的成員
	other  *model.Principal // 不是成員
	repos  *[]string        // 追蹤清單(可改)
}

// newGHEnv 追蹤 ghTestRepo;org o1 有 GitHub 憑證 ghTestToken
func newGHEnv(t *testing.T, handler func(r *http.Request) *http.Response) *ghEnv {
	t.Helper()
	fake := &ghFake{handler: handler}
	api, logs, err := githubClients(egress.Options{Transport: fake})
	if err != nil {
		t.Fatal(err)
	}
	clock := newTestClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	tokens := &ghFakeTokens{m: map[string]string{ghTestOrg + "/github": ghTestToken}}
	repos := []string{ghTestRepo}
	member := &model.Principal{User: model.User{ID: "u-member"}}
	other := &model.Principal{User: model.User{ID: "u-other"}}
	deps := githubDeps{
		Access: func(p *model.Principal, org string) error {
			if p.User.ID != "u-member" || org != ghTestOrg {
				return service.Fail(403, "not a member of this organization")
			}
			return nil
		},
		Repos:  func(string) ([]string, error) { return append([]string{}, repos...), nil },
		Tokens: tokens, API: api, Logs: logs, Now: clock.Now,
	}
	return &ghEnv{r: newGitHubReader(deps), fake: fake, clock: clock, tokens: tokens, member: member, other: other, repos: &repos}
}

// ---- 假的 GitHub 內容(從 console 的 tools_github_test.go 搬來) ----

func ghTestRun7() map[string]any {
	return map[string]any{"id": 7, "name": "Test", "display_title": "壞掉的測試", "head_branch": "main", "event": "push",
		"status": "completed", "conclusion": "failure", "head_sha": "deadbee", "run_number": 9, "run_attempt": 2,
		"created_at": "2026-11-10T16:00:00Z", "updated_at": "2026-11-10T16:03:00Z", "actor": map[string]any{"login": "tim72117"},
		"html_url": "https://github.com/x/7"}
}

// ghFakeGitHub 一個 repo(ghTestRepo)的 API;憑證不對 401;所有回應都帶 ETag(依 URI 算)並支援 If-None-Match → 304
func ghFakeGitHub(r *http.Request) *http.Response {
	if r.URL.Host == "pipelines.actions.githubusercontent.com" {
		return ghFakeLogHost(r)
	}
	if r.Header.Get("Authorization") != "Bearer "+ghTestToken {
		return fakeJSONResp(401, nil, map[string]any{"message": "Bad credentials"})
	}
	status, obj, extra := ghFakeRoute(r)
	if status == 302 {
		return fakeResp(302, map[string]string{"Location": extra}, nil)
	}
	h := map[string]string{"X-RateLimit-Limit": "5000", "X-RateLimit-Remaining": "4990"}
	if status == 200 {
		etag := fmt.Sprintf(`W/"%x"`, sha1.Sum([]byte(r.URL.RequestURI())))
		h["ETag"] = etag
		if r.Header.Get("If-None-Match") == etag {
			return fakeResp(304, h, nil)
		}
	}
	return fakeJSONResp(status, h, obj)
}

func ghFakeLogHost(r *http.Request) *http.Response {
	if r.Header.Get("Authorization") != "" {
		return fakeJSONResp(403, nil, map[string]any{"message": "token should not be sent here"})
	}
	lines := []string{}
	for i := 1; i <= 600; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	return fakeResp(200, nil, []byte(strings.Join(lines, "\n")))
}

func ghFakeRoute(r *http.Request) (status int, obj any, redirect string) {
	base := "/repos/" + ghTestRepo
	run7 := ghTestRun7()
	switch r.URL.Path {
	case base:
		return 200, map[string]any{"full_name": ghTestRepo, "description": "evoleap", "default_branch": "main", "private": false,
			"open_issues_count": 1, "stargazers_count": 3, "pushed_at": "2026-11-10T17:16:49Z", "html_url": "https://github.com/" + ghTestRepo}, ""
	case base + "/pulls":
		return 200, []any{ghFakePull(false)}, ""
	case base + "/pulls/12":
		return 200, ghFakePull(true), ""
	case base + "/pulls/12/files":
		return 200, []any{map[string]any{"filename": "web/src/routes.tsx", "status": "modified", "additions": 40, "deletions": 2}}, ""
	case base + "/commits/abc123/check-runs":
		return 200, map[string]any{"total_count": 3, "check_runs": []any{
			map[string]any{"status": "completed", "conclusion": "success"},
			map[string]any{"status": "completed", "conclusion": "failure"},
			map[string]any{"status": "in_progress", "conclusion": nil},
		}}, ""
	case base + "/actions/runs", base + "/actions/workflows/ci.yml/runs":
		runs := []any{
			map[string]any{"id": 42863301165, "name": "Deploy to Cloud Run", "display_title": "v0.35.0:兒童模式", "head_branch": "v0.35.0",
				"event": "push", "status": "completed", "conclusion": "success", "head_sha": "f8d723e", "run_number": 46,
				"run_attempt": 1, "created_at": "2026-11-10T17:16:49Z", "run_started_at": "2026-11-10T17:16:49Z",
				"updated_at": "2026-11-10T17:26:40Z", "actor": map[string]any{"login": "tim72117"}, "html_url": "https://github.com/x/1"},
			run7,
		}
		if r.URL.Query().Get("status") == "failure" {
			runs = runs[1:]
		}
		return 200, map[string]any{"total_count": 132, "workflow_runs": runs}, ""
	case base + "/actions/runs/7":
		return 200, run7, ""
	case base + "/actions/runs/7/jobs":
		return 200, map[string]any{"jobs": []any{map[string]any{"id": 99, "name": "test / test", "status": "completed", "conclusion": "failure",
			"started_at": "2026-11-10T16:00:05Z", "completed_at": "2026-11-10T16:02:55Z", "html_url": "https://github.com/x/7/job/99",
			"steps": []any{
				map[string]any{"number": 1, "name": "Set up job", "status": "completed", "conclusion": "success"},
				map[string]any{"number": 2, "name": "go test ./...", "status": "completed", "conclusion": "failure"},
			}}}}, ""
	case base + "/actions/jobs/99/logs":
		return 302, nil, "https://pipelines.actions.githubusercontent.com/log/99?sig=SECRETSIG"
	}
	return 404, map[string]any{"message": "Not Found"}, ""
}

func ghFakePull(detail bool) map[string]any {
	d := map[string]any{"number": 12, "title": "兒童模式入口", "draft": false, "user": map[string]any{"login": "tim72117"},
		"head": map[string]any{"ref": "feat/kids", "sha": "abc123"}, "base": map[string]any{"ref": "main"},
		"labels": []any{map[string]any{"name": "kids"}}, "requested_reviewers": []any{},
		"created_at": "2026-11-09T10:00:00Z", "updated_at": "2026-11-10T10:00:00Z", "html_url": "https://github.com/" + ghTestRepo + "/pull/12"}
	if detail {
		d["body"], d["additions"], d["deletions"], d["changed_files"], d["mergeable_state"] = "## 改了什麼\n- 入口", 40, 2, 1, "clean"
	}
	return d
}

// ghJSON 把回傳值轉成 JSON 文字(掃描機密用)
func ghJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// 假的自架 GitLab(只接 http.RoundTripper,不開 port;網址仍是 https://gitlab.corp.test,走 egress 的守門)

const (
	glTestHost  = "gitlab.corp.test"
	glTestToken = "glpat-SECRETTOKEN0123456789"
)

type glReq struct{ Method, Host, URL, Auth string }

type fakeGL struct {
	mu       sync.Mutex
	reqs     []glReq
	limited  bool          // 一律回 429
	retry    string        // 429 的 Retry-After
	noDiffs  bool          // /diffs 回 404(舊版 GitLab)
	gate     chan struct{} // 非 nil:專案資料的請求會等到它關閉
	traceN   int           // trace 行數(0 = 預設)
	badToken string        // 非空:token 不對時 401 的內容故意回顯這個值(測有沒有外洩)
}

func (f *fakeGL) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, glReq{r.Method, r.URL.Host, r.URL.String(), r.Header.Get("Authorization")})
	gate, limited, retry := f.gate, f.limited, f.retry
	f.mu.Unlock()
	status, hdr, body := f.handle(r, gate, limited, retry)
	var b []byte
	switch v := body.(type) {
	case string:
		b = []byte(v)
	default:
		b, _ = json.Marshal(v)
	}
	h := http.Header{"Content-Type": {"application/json"}}
	for k, v := range hdr {
		h.Set(k, v)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(bytes.NewReader(b)), Request: r}, nil
}

func (f *fakeGL) count(sub string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.reqs {
		if strings.Contains(r.URL, sub) {
			n++
		}
	}
	return n
}

func (f *fakeGL) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *fakeGL) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

type jm = map[string]any

func glPipelineJSON(id int, status string, detail bool) jm {
	p := jm{"id": id, "iid": id - 400, "sha": fmt.Sprintf("sha%d", id), "ref": "main", "status": status, "source": "push",
		"created_at": fmt.Sprintf("2026-11-10T1%d:00:00.123Z", id-500), "updated_at": "2026-11-10T12:00:00Z",
		"web_url": fmt.Sprintf("https://%s/web/shop/-/pipelines/%d", glTestHost, id)}
	if detail {
		p["user"] = jm{"username": "tim", "name": "Tim"}
		p["started_at"], p["finished_at"], p["duration"] = "2026-11-10T10:00:00Z", "2026-11-10T10:05:00Z", 300
	}
	return p
}

func glMRJSON(iid int, draft bool) jm {
	return jm{"id": 100 + iid, "iid": iid, "title": fmt.Sprintf("MR %d", iid), "draft": draft,
		"author": jm{"username": "amy", "name": "Amy"}, "source_branch": fmt.Sprintf("feat/%d", iid), "target_branch": "main",
		"labels": []any{"backend"}, "reviewers": []any{jm{"username": "tim"}}, "sha": "abc",
		"updated_at": fmt.Sprintf("2026-11-10T0%d:00:00Z", iid), "web_url": fmt.Sprintf("https://%s/web/shop/-/merge_requests/%d", glTestHost, iid),
		"detailed_merge_status": "mergeable"}
}

func (f *fakeGL) handle(r *http.Request, gate chan struct{}, limited bool, retry string) (int, map[string]string, any) {
	if r.URL.Host == "storage.corp.test" {
		return 200, nil, "should never be reached"
	}
	if r.URL.Host != glTestHost {
		return 404, nil, jm{"message": "wrong host " + r.URL.Host}
	}
	if r.Header.Get("Authorization") != "Bearer "+glTestToken {
		return 401, nil, jm{"message": "401 Unauthorized " + f.badToken}
	}
	if limited {
		return 429, map[string]string{"Retry-After": retry}, jm{"message": "slow down"}
	}
	path, q := r.URL.EscapedPath(), r.URL.Query()
	base := "/api/v4/projects/web%2Fshop"
	if path == base && gate != nil {
		<-gate
	}
	switch path {
	case base:
		return 200, nil, jm{"id": 7, "name": "shop", "path_with_namespace": "web/shop", "default_branch": "main",
			"web_url": "https://" + glTestHost + "/web/shop", "visibility": "private", "last_activity_at": "2026-11-10T12:00:00.5Z"}
	case "/api/v4/projects/web%2Fother":
		return 200, nil, jm{"id": 8, "name": "other", "path_with_namespace": "web/other"}
	case "/api/v4/projects/web%2Fother/merge_requests", "/api/v4/projects/web%2Fother/pipelines":
		return 200, nil, []any{}
	case "/api/v4/projects/web%2Fsecret":
		return 404, nil, jm{"message": "404 Project Not Found"}
	case base + "/merge_requests":
		if q.Get("state") != "opened" {
			return 400, nil, jm{"error": "state"}
		}
		if q.Get("page") == "" || q.Get("page") == "1" { // 分頁:每頁一筆,X-Next-Page
			return 200, map[string]string{"X-Next-Page": "2", "X-Total-Pages": "2"}, []any{glMRJSON(1, false)}
		}
		return 200, map[string]string{"X-Next-Page": ""}, []any{glMRJSON(2, true)}
	case base + "/merge_requests/1":
		return 200, nil, jm{"iid": 1, "title": "MR 1", "description": "## 改了什麼\n- 結帳", "author": jm{"username": "amy"},
			"head_pipeline": jm{"id": 501, "status": "failed", "web_url": "https://" + glTestHost + "/p/501"}, "changes_count": "2",
			"source_branch": "feat/1", "target_branch": "main"}
	case base + "/merge_requests/2":
		return 200, nil, jm{"iid": 2, "title": "MR 2", "draft": true}
	case base + "/merge_requests/1/approvals":
		return 200, nil, jm{"approved": false, "approvals_required": 2, "approvals_left": 1,
			"approved_by": []any{jm{"user": jm{"username": "lee"}}}}
	case base + "/merge_requests/2/approvals":
		return 404, nil, jm{"message": "404 Not found"}
	case base + "/merge_requests/1/diffs":
		if f.noDiffs {
			return 404, nil, jm{"message": "404 Not Found"}
		}
		return 200, nil, glDiffs()
	case base + "/merge_requests/1/changes":
		return 200, nil, jm{"changes": glDiffs()}
	case base + "/pipelines":
		return 200, nil, []any{glPipelineJSON(501, "failed", false), glPipelineJSON(500, "success", false)}
	case base + "/pipelines/501":
		return 200, nil, glPipelineJSON(501, "failed", true)
	case base + "/pipelines/500":
		return 200, nil, glPipelineJSON(500, "success", true)
	case base + "/pipelines/501/jobs":
		return f.jobsPage(q)
	case base + "/jobs/901/trace":
		return 200, nil, f.trace()
	case base + "/jobs/902/trace": // 轉址到別的主機(物件儲存):egress 不准
		return 302, map[string]string{"Location": "https://storage.corp.test/traces/902?sig=x"}, ""
	}
	return 404, nil, jm{"message": "404 Not Found " + path}
}

func glDiffs() []any {
	return []any{
		jm{"old_path": "a.go", "new_path": "a.go", "diff": "@@ -1,2 +1,3 @@\n-old\n+new\n+more\n ctx\n"},
		jm{"old_path": "b.go", "new_path": "b.go", "new_file": true, "diff": "@@ -0,0 +1 @@\n+hi\n"},
	}
}

func glJobJSON(id int, name, stage, status string) jm {
	return jm{"id": id, "name": name, "stage": stage, "status": status, "duration": 12.5, "allow_failure": false,
		"web_url": fmt.Sprintf("https://%s/web/shop/-/jobs/%d", glTestHost, id), "failure_reason": map[string]string{"failed": "script_failure"}[status]}
}

// jobsPage 分頁用 Link rel="next":第二頁的下一頁指到別的主機(不能跟)
func (f *fakeGL) jobsPage(q url.Values) (int, map[string]string, any) {
	if q.Get("page") == "2" {
		return 200, map[string]string{"Link": `<https://evil.test/api/v4/x?page=3>; rel="next"`}, []any{glJobJSON(900, "build", "build", "success")}
	}
	next := "https://" + glTestHost + "/api/v4/projects/web%2Fshop/pipelines/501/jobs?page=2&per_page=100"
	return 200, map[string]string{"Link": "<" + next + `>; rel="next", <` + next + `>; rel="last"`}, []any{glJobJSON(901, "test", "test", "failed")}
}

func (f *fakeGL) trace() string {
	n := f.traceN
	if n == 0 {
		n = 30
	}
	lines := []string{"section_start:1700000000:step_script\r\x1b[0K\x1b[32;1m$ go test ./...\x1b[0;m"}
	for i := 1; i <= n; i++ {
		lines = append(lines, fmt.Sprintf("\x1b[31mline %d\x1b[0m", i))
	}
	return strings.Join(append(lines, "Downloading 10%\rDownloading 100%",
		"section_end:1700000001:step_script\r\x1b[0K\x1b[31;1mERROR: Job failed: exit code 1\x1b[0;m", ""), "\n")
}

// ---- 測試的共同設定 ----

type glEnv struct {
	t    *testing.T
	fake *fakeGL
	r    *gitlabReader
	deps gitlabDeps
	clk  *testClock
	// settings:組織 → 設定;members:"組織/使用者" → 是成員
	settings map[string]GitLabSettings
	creds    map[string]string
}

func (e *glEnv) clock() time.Time { return e.clk.Now() }

func (e *glEnv) advance(d time.Duration) { e.clk.Advance(d) }

func (e *glEnv) Token(_ context.Context, org, kind string) (Cred, error) {
	if s, ok := e.creds[org]; ok && kind == CredGitLab {
		return Cred{Kind: kind, Method: "pat", Secret: s}, nil
	}
	return Cred{}, ErrNoCredential
}

func newGLEnv(t *testing.T) *glEnv {
	t.Helper()
	e := &glEnv{t: t, fake: &fakeGL{}, clk: newTestClock(time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)),
		settings: map[string]GitLabSettings{
			"acme":  {BaseURL: "https://" + glTestHost, Projects: []string{"web/shop", "web/secret"}, Saved: true},
			"other": {BaseURL: "https://" + glTestHost, Projects: []string{"web/other"}, Saved: true},
		},
		creds: map[string]string{"acme": glTestToken, "other": glTestToken}}
	e.deps = gitlabDeps{
		Access: func(p *model.Principal, org string) error {
			if p.User.ID != "u-"+org { // u-acme 只能進 acme
				return service.Fail(403, "not a member of this organization")
			}
			return nil
		},
		Tokens:    e,
		Settings:  func(org string) (GitLabSettings, error) { return e.settings[org], nil },
		Transport: e.fake,
		Now:       e.clock,
	}
	e.r = newGitLabReader(e.deps)
	return e
}

func glUser(org string) *model.Principal { return &model.Principal{User: model.User{ID: "u-" + org}} }

func (e *glEnv) overview(org string, refresh bool) (GLOverview, error) {
	return e.r.Overview(context.Background(), glUser(org), org, refresh)
}

func withTransport(d gitlabDeps, rt http.RoundTripper) gitlabDeps {
	d.Transport = rt
	return d
}

func nopBody(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }

// roundTripFunc 用函式充當 http.RoundTripper
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

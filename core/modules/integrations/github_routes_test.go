package integrations

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// 路由:用簡化的 module.API(X-Test-User 當身分)驗證路徑、參數解析與錯誤狀態碼。真正的驗證(omx_ token、角色憑證擋掉)由 core/api 的 Authed 負責,和 P1 的路由一樣。

func ghRouteServer(t *testing.T, e *ghEnv) *httptest.Server {
	t.Helper()
	users := map[string]*model.Principal{"member": e.member, "other": e.other}
	api := module.API{
		Authed: func(h module.Handler) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				p, ok := users[r.Header.Get("X-Test-User")]
				if !ok {
					http.Error(w, `{"error":"unauthorized"}`, 401)
					return
				}
				h(w, r, p)
			}
		},
		Reply: func(w http.ResponseWriter, v any, err error) {
			if err != nil {
				w.WriteHeader(service.Code(err))
				json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"result": v})
		},
	}
	mux := http.NewServeMux()
	githubReadRoutes(mux, api, e.r)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func ghGet(t *testing.T, srv *httptest.Server, user, path string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", srv.URL+path, nil)
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestGitHubReadRoutes(t *testing.T) {
	e := newGHEnv(t, ghFakeGitHub)
	srv := ghRouteServer(t, e)
	const base = "/api/orgs/o1/integrations/github"
	repo := "?repo=tim72117%2Fevoleap"

	ok := map[string]string{
		"/overview?refresh=true":                 `"repos"`,
		"/runs" + repo + "&status=failure":       `"total":132`,
		"/runs/7/jobs" + repo:                    `"test / test"`,
		"/jobs/99/log" + repo + "&lines=3":       `line 600`,
		"/pull" + repo + "&number=12":            `"changedFiles":1`,
		"/runs" + repo + "&workflow=ci.yml":      `"runs"`,
		"/runs" + repo + "&limit=5&branch=x%2Fy": `"runs"`,
	}
	for p, want := range ok {
		if code, out := ghGet(t, srv, "member", base+p); code != 200 || !strings.Contains(out, want) {
			t.Errorf("%s:%d %s", p, code, out)
		}
	}
	bad := map[string]int{
		"/runs":                            400, // repo 必填
		"/runs" + repo + "&limit=abc":      400,
		"/runs" + repo + "&status=a%26b":   400,
		"/runs/abc/jobs" + repo:            400,
		"/runs/0/jobs" + repo:              400,
		"/jobs/99/log" + repo + "&lines=x": 400,
		"/pull" + repo:                     400, // number 必填
		"/pull" + repo + "&number=-1":      400,
		"/runs?repo=other%2Frepo":          403, // 沒追蹤
		"/pull?repo=other%2Frepo&number=1": 403,
		"/pull" + repo + "&number=99":      404, // GitHub 沒有這個 PR
	}
	for p, want := range bad {
		if code, out := ghGet(t, srv, "member", base+p); code != want {
			t.Errorf("%s:%d(要 %d) %s", p, code, want, out)
		}
	}
	// 沒登入 401;非成員 403(所有路由)
	for _, p := range []string{"/overview", "/runs" + repo, "/runs/7/jobs" + repo, "/jobs/99/log" + repo, "/pull" + repo + "&number=12"} {
		if code, _ := ghGet(t, srv, "", base+p); code != 401 {
			t.Errorf("未登入 %s:%d", p, code)
		}
		if code, out := ghGet(t, srv, "other", base+p); code != 403 || strings.Contains(out, ghTestToken) {
			t.Errorf("非成員 %s:%d %s", p, code, out)
		}
	}
	// 只有 GET
	req, _ := http.NewRequest("POST", srv.URL+base+"/overview", nil)
	req.Header.Set("X-Test-User", "member")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 405 {
		t.Errorf("POST 要 405:%v %v", resp, err)
	}
	// 上游只收到 GET
	for _, r := range e.fake.requests() {
		if r.Method != "GET" {
			t.Fatalf("只讀:%+v", r)
		}
	}
}

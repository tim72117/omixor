package integrations

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"omixor-core/httperr"
	"omixor-core/model"
	"omixor-core/module"
)

// 路由:用測試用的 module.API(Authed 依 X-User 標頭組出人類身分,X-Agent 標頭組出角色身分)

func glTestAPI() module.API {
	authed := func(h module.Handler) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			u := r.Header.Get("X-User")
			if u == "" {
				http.Error(w, "unauthorized", 401)
				return
			}
			p := &model.Principal{User: model.User{ID: u}}
			if r.Header.Get("X-Agent") != "" {
				p.Agent = &model.AgentIdentity{Org: "acme", AgentID: "a1"}
			}
			h(w, r, p)
		}
	}
	return module.API{
		Authed: authed,
		Reply: func(w http.ResponseWriter, v any, err error) {
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				in := httperr.Classify(err)
				w.WriteHeader(in.StatusOr(500))
				_ = json.NewEncoder(w).Encode(map[string]any{"error": in.Msg})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": v})
		},
	}
}

func glGetRoute(t *testing.T, e *glEnv, path, user string, agent bool) (int, string) {
	t.Helper()
	mux := http.NewServeMux()
	gitlabReadRoutes(mux, glTestAPI(), e.r)
	req := httptest.NewRequest("GET", path, nil)
	if user != "" {
		req.Header.Set("X-User", user)
	}
	if agent {
		req.Header.Set("X-Agent", "1")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestGitLabReadRoutes(t *testing.T) {
	e := newGLEnv(t)
	base := "/api/orgs/acme/integrations/gitlab"
	code, body := glGetRoute(t, e, base+"/overview?refresh=1", "u-acme", false)
	var ov struct {
		Result GLOverview `json:"result"`
	}
	if code != 200 || json.Unmarshal([]byte(body), &ov) != nil || len(ov.Result.Projects) != 1 || len(ov.Result.MRs) != 2 {
		t.Fatalf("%d %s", code, body)
	}
	for path, want := range map[string]string{
		base + "/pipelines/501/jobs?project=web%2Fshop":   `"stages":["build","test"]`,
		base + "/jobs/901/log?project=web%2Fshop&lines=3": "ERROR: Job failed",
		base + "/mr?project=web%2Fshop&iid=1":             `"changesCount":"2"`,
	} {
		if code, body := glGetRoute(t, e, path, "u-acme", false); code != 200 || !strings.Contains(body, want) {
			t.Errorf("%s → %d %s", path, code, body)
		}
	}
	// 狀態碼:沒登入 401、非成員 403、沒追蹤的專案 403、角色憑證 403、參數錯 400
	cases := []struct {
		path, user string
		agent      bool
		want       int
	}{
		{base + "/overview", "", false, 401},
		{base + "/overview", "u-other", false, 403},
		{base + "/overview", "u-acme", true, 403},
		{base + "/mr?project=web%2Fother&iid=1", "u-acme", false, 403},
		{base + "/mr?project=web%2Fshop", "u-acme", false, 400},
		{base + "/pipelines/abc/jobs?project=web%2Fshop", "u-acme", false, 400},
		{base + "/jobs/901/log?project=web%2Fshop&lines=x", "u-acme", false, 400},
		{base + "/jobs/901/log", "u-acme", false, 400},
	}
	for _, c := range cases {
		if code, body := glGetRoute(t, e, c.path, c.user, c.agent); code != c.want {
			t.Errorf("%s user=%q agent=%v → %d %s,要 %d", c.path, c.user, c.agent, code, body, c.want)
		}
	}
}

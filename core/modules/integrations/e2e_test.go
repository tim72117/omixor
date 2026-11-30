package integrations_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"omixor-core/client"
	"omixor-core/model"
	"omixor-core/modules/integrations"
	"omixor-core/service"
)

// 端對端:真的 core/api 路由 + 內嵌 PostgreSQL + 真的模組接線(integrations.Service 的預設依賴、預設驗證),
// 只有「對外連線」換成假的 transport(UseTestConfig):GitHub、GitLab、Google 都是假的上游。
// 驗證整條路:管理員用 POST credentials 存憑證(先驗證)→ 成員用 omx_ token 讀 → 各種不該通過的身分與範圍都被擋、回應不含機密。

const (
	e2eGitHubToken = "ghp_E2eSecretTokenValue0123456789abcdefgh"
	e2eGitLabToken = "glpat-E2eSecretTokenValue0123"
	e2eGitHost     = "gitlab.corp.test"
	e2eSHA         = "0123456789abcdef0123456789abcdef01234567"
)

// e2eNet 假的對外網路:依主機分派給三個假上游,並記錄各主機收到的 Authorization(有沒有把憑證帶去不該去的地方)
type e2eNet struct {
	google integrations.FakeGoogle
	mu     sync.Mutex
	auths  map[string][]string // 主機 → 收到的 Authorization / PRIVATE-TOKEN
	hosts  []string            // 所有連過的主機
}

func (n *e2eNet) RoundTrip(r *http.Request) (*http.Response, error) {
	h := r.URL.Hostname()
	n.mu.Lock()
	n.auths[h] = append(n.auths[h], r.Header.Get("Authorization")+"|"+r.Header.Get("PRIVATE-TOKEN"))
	n.hosts = append(n.hosts, h)
	n.mu.Unlock()
	switch {
	case h == "api.github.com" || strings.HasSuffix(h, ".githubusercontent.com"):
		return e2eGitHub(r), nil
	case h == e2eGitHost:
		return e2eGitLab(r), nil
	case strings.HasSuffix(h, ".googleapis.com"):
		return n.toGoogle(r)
	}
	return e2eReply(404, nil, `{"message":"unexpected host `+h+`"}`), nil
}

// toGoogle 把 *.googleapis.com 的請求轉到假的 Google(同一個 httptest 伺服器)
func (n *e2eNet) toGoogle(r *http.Request) (*http.Response, error) {
	u, _ := url.Parse(n.google.URL())
	r2 := r.Clone(r.Context())
	r2.URL.Scheme, r2.URL.Host, r2.Host = u.Scheme, u.Host, u.Host
	r2.RequestURI = ""
	return http.DefaultTransport.RoundTrip(r2)
}

func (n *e2eNet) sawAuth(host, sub string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, a := range n.auths[host] {
		if strings.Contains(a, sub) {
			return true
		}
	}
	return false
}

func (n *e2eNet) contacted(host string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, h := range n.hosts {
		if h == host {
			return true
		}
	}
	return false
}

func e2eReply(status int, h map[string]string, body string) *http.Response {
	resp := &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
	for k, v := range h {
		resp.Header.Set(k, v)
	}
	return resp
}

func e2eJSON(status int, v any) *http.Response {
	b, _ := json.Marshal(v)
	return e2eReply(status, map[string]string{"Content-Type": "application/json"}, string(b))
}

// ---- 假 GitHub ----

func e2eGitHub(r *http.Request) *http.Response {
	if r.URL.Hostname() == "pipelines.actions.githubusercontent.com" { // log 主機:不該收到憑證
		if r.Header.Get("Authorization") != "" {
			return e2eReply(403, nil, "credential leaked to the log host")
		}
		return e2eReply(200, nil, "step 1\nThis reverts commit "+e2eSHA+"\nAuthorization: Bearer Zq9Xk2LmN8pR4tVw7yBc\nusing "+e2eGitHubToken+"\nlast line\n")
	}
	if r.Header.Get("Authorization") != "Bearer "+e2eGitHubToken {
		return e2eJSON(401, map[string]any{"message": "Bad credentials"})
	}
	base := "/repos/acme/web"
	switch r.URL.Path {
	case "/user":
		return e2eJSON(200, map[string]any{"login": "octo"})
	case base:
		return e2eJSON(200, map[string]any{"full_name": "acme/web", "default_branch": "main", "html_url": "https://github.com/acme/web"})
	case base + "/pulls":
		return e2eJSON(200, []any{})
	case base + "/pulls/12":
		return e2eJSON(200, map[string]any{"number": 12, "title": "pr", "head": map[string]any{"ref": "f", "sha": "abc123"}, "base": map[string]any{"ref": "main"},
			"user": map[string]any{"login": "octo"}, "body": "hello", "mergeable_state": "clean"})
	case base + "/pulls/12/files":
		return e2eJSON(200, []any{})
	case base + "/actions/runs":
		return e2eJSON(200, map[string]any{"total_count": 1, "workflow_runs": []any{map[string]any{"id": 7, "name": "CI", "head_branch": "main",
			"status": "completed", "conclusion": "failure", "head_sha": "deadbee", "run_number": 3, "created_at": "2026-11-10T16:00:00Z", "updated_at": "2026-11-10T16:03:00Z"}}})
	case base + "/actions/runs/7":
		return e2eJSON(200, map[string]any{"id": 7, "name": "CI", "head_branch": "main", "status": "completed", "conclusion": "failure",
			"head_sha": "deadbee", "run_number": 3, "created_at": "2026-11-10T16:00:00Z", "updated_at": "2026-11-10T16:03:00Z"})
	case base + "/actions/runs/7/jobs":
		return e2eJSON(200, map[string]any{"jobs": []any{map[string]any{"id": 99, "name": "test", "status": "completed", "conclusion": "failure"}}})
	case base + "/actions/jobs/99/logs":
		return e2eReply(302, map[string]string{"Location": "https://pipelines.actions.githubusercontent.com/log/99?sig=SECRETSIG"}, "")
	}
	return e2eJSON(404, map[string]any{"message": "Not Found"})
}

// ---- 假 GitLab(自建站,主機 e2eGitHost) ----

func e2eGitLab(r *http.Request) *http.Response {
	if r.Header.Get("PRIVATE-TOKEN") != e2eGitLabToken && r.Header.Get("Authorization") != "Bearer "+e2eGitLabToken {
		return e2eJSON(401, map[string]any{"message": "401 Unauthorized"})
	}
	base := "/api/v4/projects/web%2Fshop"
	switch r.URL.EscapedPath() {
	case "/api/v4/personal_access_tokens/self":
		return e2eJSON(200, map[string]any{"name": "ci", "user_id": 5, "scopes": []string{"read_api"}, "active": true})
	case base:
		return e2eJSON(200, map[string]any{"id": 7, "name": "shop", "path_with_namespace": "web/shop", "default_branch": "main"})
	case base + "/merge_requests":
		return e2eJSON(200, []any{map[string]any{"iid": 1, "title": "MR 1", "author": map[string]any{"username": "amy"}}})
	case base + "/merge_requests/1":
		return e2eJSON(200, map[string]any{"iid": 1, "title": "MR 1", "description": "desc", "author": map[string]any{"username": "amy"}, "changes_count": "1"})
	case base + "/merge_requests/1/approvals":
		return e2eJSON(200, map[string]any{"approved": false})
	case base + "/merge_requests/1/diffs":
		return e2eJSON(200, []any{})
	case base + "/pipelines":
		return e2eJSON(200, []any{map[string]any{"id": 501, "status": "failed", "ref": "main", "sha": "abc"}})
	case base + "/pipelines/501/jobs":
		return e2eJSON(200, []any{map[string]any{"id": 901, "name": "test", "stage": "test", "status": "failed"}})
	case base + "/jobs/901/trace":
		return e2eReply(200, nil, "$ go test\nThis reverts commit "+e2eSHA+"\ntoken="+e2eGitLabToken+"\nFAIL\n")
	}
	return e2eJSON(404, map[string]any{"message": "404 Not Found"})
}

// ---- 環境 ----

type e2e struct {
	*env
	net                 *e2eNet
	boss, alice, carol  *client.Client
	agentAuth, oauthTok string
}

// newE2E 組織 o1:boss 是管理員、alice 是成員、carol 不是成員(只在 o2,已登入);有加密金鑰;ADC 專案允許清單只有 o1 → proj-one
func newE2E(t *testing.T) *e2e {
	t.Helper()
	n := &e2eNet{google: integrations.NewFakeGoogle(t), auths: map[string][]string{}}
	integrations.UseTestConfig(t, integrations.Config{GCPProjects: integrations.GCPAllowList{"o1": {"proj-one"}}}, n, n.google.URL())
	env, boss, alice := credEnv(t, true)
	if _, err := boss.CreateOrg("o2", "組織二"); err != nil { // carol 只在 o2:能登入,但不是 o1 的成員
		t.Fatal(err)
	}
	if _, err := boss.SaveMember("o2", "carol@example.com", "member"); err != nil {
		t.Fatal(err)
	}
	x := &e2e{env: env, net: n, boss: boss, alice: alice, carol: env.login("evo-carol"), oauthTok: model.OAuthTokenPrefix + "0123456789abcdef"}
	x.agentAuth = x.claimAgent()
	return x
}

// claimAgent 建立角色並領任務,回傳角色憑證(Authorization 的值)
func (x *e2e) claimAgent() string {
	x.t.Helper()
	if _, err := x.boss.SaveAgent("o1", agentNamed("cto")); err != nil {
		x.t.Fatal(err)
	}
	if _, err := x.boss.AssignTask("o1", service.TaskInput{AgentID: "cto", Title: "t"}); err != nil {
		x.t.Fatal(err)
	}
	cl, err := x.boss.ClaimTask("o1", service.ClaimInput{AgentID: "cto"})
	if err != nil || cl.Credential == nil {
		x.t.Fatal(cl, err)
	}
	return "cto:" + cl.Credential.Secret
}

// as 用指定的 Authorization 值送請求(空 = 不帶)
func (x *e2e) as(auth, method, path, body string) (int, string) {
	x.t.Helper()
	req, _ := http.NewRequest(method, x.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (x *e2e) get(c *client.Client, path string) (int, string) {
	x.t.Helper()
	return raw(x.t, x.env, c, "GET", path, "")
}

func (x *e2e) post(c *client.Client, path, body string) (int, string) {
	x.t.Helper()
	return raw(x.t, x.env, c, "POST", path, body)
}

func (x *e2e) want(code int, got int, out string, what string, notIn ...string) {
	x.t.Helper()
	if got != code {
		x.t.Fatalf("%s:要 %d,實際 %d %s", what, code, got, out)
	}
	for _, s := range notIn {
		if strings.Contains(out, s) {
			x.t.Fatalf("%s:回應含有機密 %q:%s", what, s, out)
		}
	}
}

// denied 這些身分一律不能讀 path:非成員 403、角色憑證與 OAuth 不能用(都不是 omx_ 使用者 token)、沒登入 401
func (x *e2e) denied(path string, secrets ...string) {
	x.t.Helper()
	code, out := x.get(x.carol, path)
	x.want(403, code, out, "非成員 "+path, secrets...)
	if code, out = x.as(x.agentAuth, "GET", path, ""); code != 401 && code != 403 {
		x.t.Fatalf("角色憑證讀 %s 要被擋:%d %s", path, code, out)
	}
	if code, out = x.as(x.oauthTok, "GET", path, ""); code != 403 {
		x.t.Fatalf("OAuth 讀 %s 要 403:%d %s", path, code, out)
	}
	if code, _ = x.as("", "GET", path, ""); code != 401 {
		x.t.Fatalf("沒登入讀 %s 要 401:%d", path, code)
	}
}

// saveCredential 管理員存憑證(經過驗證),回應與狀態都不含機密
func (x *e2e) saveCredential(kind, body, account string, secrets ...string) {
	x.t.Helper()
	code, out := x.post(x.boss, credBase+"/"+kind, body)
	x.want(200, code, out, "管理員存 "+kind+" 憑證", secrets...)
	if !strings.Contains(out, account) || !strings.Contains(out, `"configured":true`) {
		x.t.Fatalf("存 %s 憑證的狀態:%s", kind, out)
	}
	code, out = x.get(x.alice, credBase)
	x.want(200, code, out, "成員讀憑證狀態", secrets...)
}

const o1 = "/api/orgs/o1/integrations/"

func TestE2EGitHub(t *testing.T) {
	x := newE2E(t)
	secrets := []string{e2eGitHubToken, "SECRETSIG"}

	// 設定:成員不能改、管理員可以;沒憑證前讀 404
	if code, out := x.post(x.alice, o1+"github", `{"repos":["acme/web"]}`); code != 403 {
		t.Fatalf("成員改設定要 403:%d %s", code, out)
	}
	code, out := x.post(x.boss, o1+"github", `{"repos":["acme/web"]}`)
	x.want(200, code, out, "管理員設定追蹤 repo")
	code, out = x.get(x.alice, o1+"github/overview")
	x.want(404, code, out, "還沒設憑證")

	// 先存憑證:成員不行;壞 token 被上游拒絕不存;對的 token 存起來
	if code, out = x.post(x.alice, credBase+"/github", `{"token":"`+e2eGitHubToken+`"}`); code != 403 {
		t.Fatalf("成員存憑證要 403:%d", code)
	}
	code, out = x.post(x.boss, credBase+"/github", `{"token":"ghp_wrongTokenValue0123456789abcdef"}`)
	x.want(400, code, out, "壞 token", "wrongTokenValue")
	x.saveCredential("github", `{"token":"`+e2eGitHubToken+`"}`, "octo", secrets...)

	// 成員讀:概況、執行、jobs、log、PR
	for _, p := range []string{"github/overview", "github/runs?repo=acme/web", "github/runs/7/jobs?repo=acme/web", "github/pull?repo=acme/web&number=12"} {
		code, out = x.get(x.alice, o1+p)
		x.want(200, code, out, "成員讀 "+p, secrets...)
	}
	code, out = x.get(x.boss, o1+"github/overview")
	x.want(200, code, out, "管理員也能讀", secrets...)
	if !strings.Contains(out, "acme/web") {
		t.Fatalf("概況要有追蹤的 repo:%s", out)
	}

	// log:轉址到 log 主機(不帶憑證),輸出遮機密、保留 git id
	code, out = x.get(x.alice, o1+"github/jobs/99/log?repo=acme/web&lines=50")
	x.want(200, code, out, "job log", secrets...)
	if !strings.Contains(out, e2eSHA) || !strings.Contains(out, "last line") || strings.Contains(out, "Zq9Xk2LmN8pR4tVw7yBc") {
		t.Fatalf("log 要保留 git id、遮掉 Authorization:%s", out)
	}
	if x.net.sawAuth("pipelines.actions.githubusercontent.com", "Bearer") {
		t.Fatal("憑證不能送到 log 主機")
	}

	// 沒追蹤的 repo 403(不連上游);非成員、角色憑證、OAuth、沒登入都不行
	before := len(x.net.hosts)
	for _, p := range []string{"github/runs?repo=other/repo", "github/jobs/99/log?repo=other/repo", "github/pull?repo=other/repo&number=1"} {
		code, out = x.get(x.alice, o1+p)
		x.want(403, code, out, "沒追蹤的 repo "+p)
	}
	if len(x.net.hosts) != before {
		t.Fatal("沒追蹤的 repo 不該連到 GitHub")
	}
	for _, p := range []string{"github/overview", "github/runs?repo=acme/web", "github/jobs/99/log?repo=acme/web"} {
		x.denied(o1+p, secrets...)
	}

	// 刪掉憑證後讀不到(404);GET 單筆憑證沒有路由
	code, out = x.post(x.boss, credBase+"/github/delete", "")
	x.want(200, code, out, "刪憑證")
	code, out = x.get(x.alice, o1+"github/overview")
	x.want(404, code, out, "刪掉後")
}

func TestE2EGitLab(t *testing.T) {
	x := newE2E(t)
	secrets := []string{e2eGitLabToken}

	// 驗證憑證要連設定的自建主機:先設網址與專案(管理員),才存憑證
	if code, out := x.post(x.alice, o1+"gitlab", `{"baseUrl":"https://`+e2eGitHost+`"}`); code != 403 {
		t.Fatalf("成員改設定要 403:%d %s", code, out)
	}
	code, out := x.post(x.boss, o1+"gitlab", `{"baseUrl":"https://`+e2eGitHost+`","projects":["web/shop"]}`)
	x.want(200, code, out, "管理員設定 GitLab")
	code, out = x.get(x.alice, o1+"gitlab/overview")
	x.want(404, code, out, "還沒設憑證")
	if code, _ = x.post(x.alice, credBase+"/gitlab", `{"token":"`+e2eGitLabToken+`"}`); code != 403 {
		t.Fatal("成員存憑證要 403")
	}
	code, out = x.post(x.boss, credBase+"/gitlab", `{"token":"glpat-wrongTokenValue0123456"}`)
	x.want(400, code, out, "壞 token", "wrongTokenValue")
	x.saveCredential("gitlab", `{"token":"`+e2eGitLabToken+`"}`, "user #5", secrets...)
	if !x.net.contacted(e2eGitHost) {
		t.Fatal("驗證要連設定的 GitLab 主機")
	}

	for _, p := range []string{"gitlab/overview", "gitlab/pipelines/501/jobs?project=web/shop", "gitlab/mr?project=web/shop&iid=1"} {
		code, out = x.get(x.alice, o1+p)
		x.want(200, code, out, "成員讀 "+p, secrets...)
	}
	code, out = x.get(x.alice, o1+"gitlab/jobs/901/log?project=web/shop&lines=50")
	x.want(200, code, out, "job 紀錄", secrets...)
	if !strings.Contains(out, e2eSHA) || !strings.Contains(out, "FAIL") {
		t.Fatalf("紀錄要保留 git id:%s", out)
	}

	before := len(x.net.hosts)
	for _, p := range []string{"gitlab/jobs/901/log?project=web/other", "gitlab/mr?project=web/other&iid=1", "gitlab/pipelines/501/jobs?project=web/other"} {
		code, out = x.get(x.alice, o1+p)
		x.want(403, code, out, "沒追蹤的專案 "+p)
	}
	if len(x.net.hosts) != before {
		t.Fatal("沒追蹤的專案不該連到 GitLab")
	}
	for _, p := range []string{"gitlab/overview", "gitlab/jobs/901/log?project=web/shop", "gitlab/mr?project=web/shop&iid=1"} {
		x.denied(o1+p, secrets...)
	}
}

func TestE2EGCP(t *testing.T) {
	x := newE2E(t)
	g := x.net.google
	sa := g.SAJSON(t)
	secrets := []string{g.SAJSON(t), "PRIVATE KEY", "MIIE", g.URL(), integrations.FakeADCToken, integrations.FakeSAToken}

	// 沒憑證 = ADC:設定的專案要在伺服器允許清單(o1 → proj-one);成員不能改設定
	if code, out := x.post(x.alice, o1+"gcp/settings", `{"project":"proj-one","region":"asia-east1"}`); code != 403 {
		t.Fatalf("成員改設定要 403:%d %s", code, out)
	}
	code, out := x.post(x.boss, o1+"gcp/settings", `{"project":"proj-other","region":"asia-east1"}`)
	x.want(403, code, out, "ADC 專案不在清單")
	code, out = x.post(x.boss, o1+"gcp/settings", `{"project":"proj-one","region":"asia-east1","services":["api"]}`)
	x.want(200, code, out, "ADC 專案在清單")
	if !strings.Contains(out, `"auth":"adc"`) {
		t.Fatalf("沒金鑰用 ADC:%s", out)
	}
	code, out = x.get(x.alice, o1+"gcp/overview")
	x.want(200, code, out, "ADC 讀概況", secrets...)
	if g.Hits("/computeMetadata/v1/instance/service-accounts/default/token") == 0 || g.Hits("/token") != 0 {
		t.Fatal("沒金鑰要走 metadata(ADC),不該換 SA token")
	}

	// 存服務帳戶金鑰:成員不行;壞金鑰(token 端點拒絕)400 不存;對的存起來,之後改用金鑰
	if code, _ = x.post(x.alice, credBase+"/gcp", `{"serviceAccountJson":`+sa+`}`); code != 403 {
		t.Fatal("成員存憑證要 403")
	}
	g.Set("/token", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Invalid JWT Signature."}`)
	})
	code, out = x.post(x.boss, credBase+"/gcp", `{"serviceAccountJson":`+sa+`}`)
	x.want(400, code, out, "金鑰被 Google 拒絕", secrets...)
	if _, err := x.st.GetOrgSecret("o1", "gcp"); err == nil {
		t.Fatal("被拒絕的金鑰不該存")
	}
	g.Set("/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"`+integrations.FakeSAToken+`","expires_in":3600,"token_type":"Bearer"}`)
	})
	x.saveCredential("gcp", `{"method":"service_account","serviceAccountJson":`+sa+`}`, integrations.FakeSAEmail, secrets...)

	// 用金鑰:專案不受 ADC 清單限制;讀的時候走 token 端點(不是 metadata)
	meta := g.Hits("/computeMetadata/v1/instance/service-accounts/default/token")
	code, out = x.post(x.boss, o1+"gcp/settings", `{"project":"proj-other","region":"asia-east1","services":["api"]}`)
	x.want(200, code, out, "有金鑰不看 ADC 清單", secrets...)
	if !strings.Contains(out, `"auth":"service_account"`) {
		t.Fatalf("有金鑰要用金鑰:%s", out)
	}
	for _, p := range []string{"gcp/overview?refresh=1", "gcp/settings", "gcp/revisions?service=api", "gcp/logs?service=api&limit=5", "gcp/metrics?service=api"} {
		code, out = x.get(x.alice, o1+p)
		if code != 200 {
			t.Fatalf("成員讀 %s:%d %s", p, code, out)
		}
		x.want(200, code, out, "成員讀 "+p, secrets...)
	}
	if g.Hits("/token") == 0 || g.Hits("/computeMetadata/v1/instance/service-accounts/default/token") != meta {
		t.Fatal("有金鑰要走 SA token 端點,不能再用 metadata")
	}

	// 沒追蹤的 service 403;非成員、角色憑證、OAuth、沒登入都不行
	code, out = x.get(x.alice, o1+"gcp/logs?service=ghost")
	x.want(403, code, out, "沒追蹤的 service")
	for _, p := range []string{"gcp/overview", "gcp/settings", "gcp/logs?service=api", "gcp/metrics?service=api"} {
		x.denied(o1+p, secrets...)
	}
	if code, _ = x.as(x.agentAuth, "POST", o1+"gcp/settings", `{"project":"proj-one"}`); code != 401 && code != 403 {
		t.Fatalf("角色憑證不能改設定:%d", code)
	}

	// 刪金鑰後回到 ADC:專案 proj-other 不在清單 → 讀取 403
	code, out = x.post(x.boss, credBase+"/gcp/delete", "")
	x.want(200, code, out, "刪金鑰")
	code, out = x.get(x.alice, o1+"gcp/overview?refresh=1")
	x.want(403, code, out, "回到 ADC 後專案不在允許清單", secrets...)
}

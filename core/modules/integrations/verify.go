package integrations

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"omixor-core/egress"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 存憑證之前先驗證(用憑證打一次平台的「我是誰」API):驗證不過就不存。
// 驗證做成可注入的介面(登記的種類見 kinds.go):GitHub、GitLab 是真的 HTTP 驗證(走 NewClient / Fetch:SSRF 防護、大小上限、錯誤不帶機密),
// GCP 用服務帳戶金鑰向 token 端點換 token(gcp_auth.go);測試與宿主可以換掉。

// Verifier 驗證一份憑證。base 是平台網址(GitLab 自建站;空 = 平台預設)。
// 失敗的錯誤要能安全對外:憑證被拒用 Rejected,連不上等用 PublicError(egress.go),不可以夾帶憑證
type Verifier interface {
	Verify(ctx context.Context, c Cred, base string) (Identity, error)
}

// Rejected 平台拒絕了憑證(401、403、被撤銷或停用)。訊息固定、不帶憑證與上游內容
var Rejected = orgcreds.Rejected

// DefaultVerifiers 三個平台的驗證,都走 d(測試注入假的 Doer 用)。
// 正式的驗證是 kinds.go 登記的 Verify(GitLab 另外讀組織設定的網址、用能連內網主機與自訂 CA 的 client,GCP 用核心的時鐘)
func DefaultVerifiers(d egress.Doer) map[string]Verifier {
	return map[string]Verifier{
		CredGitHub: githubVerifier{d: d},
		CredGitLab: gitlabVerifier{d: d},
		CredGCP:    newGCPVerifier(gcpDeps{Doer: d}),
	}
}

// get 送 GET(帶憑證標頭),回傳狀態與 body;連線失敗回 PublicError。狀態碼非 2xx 交給 rejectedBy 判斷
func get(ctx context.Context, d egress.Doer, url string, header map[string]string) (*egress.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, service.Fail(400, "invalid platform URL")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	return egress.Fetch(d, req)
}

// rejectedBy 非 2xx:401、403 是憑證被拒;其他是平台暫時有問題(502,不是憑證的錯)
func rejectedBy(platform string, r *egress.Response) error {
	switch r.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return Rejected(platform, fmt.Sprintf("HTTP %d", r.Status))
	}
	return service.Fail(502, "%s returned HTTP %d while verifying the credential; try again later", platform, r.Status)
}

// ---- GitHub:GET /user ----

type githubVerifier struct{ d egress.Doer }

func (v githubVerifier) Verify(ctx context.Context, c Cred, _ string) (Identity, error) {
	r, err := get(ctx, v.d, "https://api.github.com/user", map[string]string{
		"Authorization":        "Bearer " + c.Secret,
		"Accept":               "application/vnd.github+json",
		"X-GitHub-Api-Version": "2022-11-28",
	})
	if err != nil {
		return Identity{}, err
	}
	if !r.OK() {
		return Identity{}, rejectedBy("GitHub", r)
	}
	var u struct {
		Login string `json:"login"`
	}
	if json.Unmarshal(r.Body, &u) != nil || u.Login == "" {
		return Identity{}, service.Fail(502, "GitHub returned an unexpected response while verifying the credential")
	}
	return Identity{Account: u.Login, Scopes: splitScopes(r.Header.Get("X-OAuth-Scopes"))}, nil
}

func splitScopes(h string) []string {
	var out []string
	for _, s := range strings.Split(h, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ---- GitLab:GET /api/v4/personal_access_tokens/self ----

type gitlabVerifier struct{ d egress.Doer }

const gitlabDefaultBase = "https://gitlab.com"

func (v gitlabVerifier) Verify(ctx context.Context, c Cred, base string) (Identity, error) {
	if base == "" {
		base = gitlabDefaultBase
	}
	r, err := get(ctx, v.d, strings.TrimSuffix(base, "/")+"/api/v4/personal_access_tokens/self", map[string]string{
		"PRIVATE-TOKEN": c.Secret,
	})
	if err != nil {
		return Identity{}, err
	}
	if !r.OK() {
		return Identity{}, rejectedBy("GitLab", r)
	}
	var t struct {
		Name    string   `json:"name"`
		UserID  int64    `json:"user_id"`
		Scopes  []string `json:"scopes"`
		Active  *bool    `json:"active"`
		Revoked bool     `json:"revoked"`
	}
	if json.Unmarshal(r.Body, &t) != nil || t.UserID == 0 {
		return Identity{}, service.Fail(502, "GitLab returned an unexpected response while verifying the credential")
	}
	if t.Revoked || (t.Active != nil && !*t.Active) {
		return Identity{}, Rejected("GitLab", "the token is revoked or inactive")
	}
	return Identity{Account: fmt.Sprintf("user #%d (token %q)", t.UserID, t.Name), Scopes: t.Scopes}, nil
}

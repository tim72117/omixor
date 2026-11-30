package jira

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

// 這個模組擁有的憑證種類 jira,登記到核心的 orgcreds(加密、write-only、權限、稽核、路由都是核心的)。
//
//	basic  token 欄位放「email:API token」(Jira Cloud;自建站也可以用「帳號:密碼」),請求帶 Authorization: Basic
//	pat    Server / Data Center 的個人存取權杖,請求帶 Authorization: Bearer
//
// 驗證 = 用該組織設定的 Jira 網址打 GET <網址>/rest/api/2/myself(走 core/egress:SSRF 防護、同主機轉址、大小與時限);
// 帳號 = displayName(沒有用 emailAddress)。網址還沒設定時不能存憑證。

// CredKind 憑證種類(對應 store 的 omixor_org_secrets.kind)
const CredKind = "jira"

// 憑證的 method
const (
	methodBasic = "basic"
	methodPAT   = "pat"
)

func init() {
	orgcreds.RegisterKind(orgcreds.Kind{ID: CredKind, Label: "Jira", Methods: []string{methodBasic, methodPAT}, Parse: parseCred, Verify: verifyJira})
}

// parseCred 輸入檢查:一般 token 規則,basic 另外要是「帳號:token」。錯誤訊息不回顯輸入
func parseCred(method string, in orgcreds.CredentialInput) (secret, hint string, err error) {
	secret, hint, err = orgcreds.ParseTokenInput(in)
	if err != nil {
		return "", "", err
	}
	if method == methodBasic {
		user, pass, ok := strings.Cut(secret, ":")
		if !ok || user == "" || pass == "" {
			return "", "", service.Fail(400, "for method basic the token must be \"email:API token\" (for example me@example.com:abc123)")
		}
	}
	return secret, hint, nil
}

// authHeader Authorization 標頭的值
func authHeader(c orgcreds.Cred) string {
	if c.Method == methodBasic {
		return "Basic " + b64(c.Secret)
	}
	return "Bearer " + c.Secret
}

// verifyJira 用憑證打 /rest/api/2/myself。env.Doer 有就用(測試、宿主注入),沒有用模組維運設定建的 client
func verifyJira(ctx context.Context, env orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
	st, err := newSvc(env.Svc).load(env.Org)
	if err != nil {
		return orgcreds.Identity{}, err
	}
	if st.BaseURL == "" {
		return orgcreds.Identity{}, service.Fail(400, "set the Jira URL first (POST /api/orgs/{org}/integrations/jira/settings), then save the credential")
	}
	var d egress.Doer = env.Doer
	if d == nil {
		d, _ = configDoers(loadConfig())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, st.BaseURL+"/rest/api/2/myself", nil)
	if err != nil {
		return orgcreds.Identity{}, service.Fail(400, "invalid Jira URL")
	}
	req.Header.Set("Authorization", authHeader(c))
	req.Header.Set("Accept", "application/json")
	r, err := egress.Fetch(d, req)
	if err != nil {
		return orgcreds.Identity{}, err
	}
	if !r.OK() {
		switch r.Status {
		case http.StatusUnauthorized, http.StatusForbidden:
			return orgcreds.Identity{}, orgcreds.Rejected("Jira", fmt.Sprintf("HTTP %d", r.Status))
		}
		return orgcreds.Identity{}, service.Fail(502, "Jira returned HTTP %d while verifying the credential; try again later", r.Status)
	}
	var me struct {
		DisplayName  string `json:"displayName"`
		EmailAddress string `json:"emailAddress"`
		Name         string `json:"name"`
	}
	acct := ""
	if json.Unmarshal(r.Body, &me) == nil {
		acct = firstNonEmpty(me.DisplayName, me.EmailAddress, me.Name)
	}
	if acct == "" {
		return orgcreds.Identity{}, service.Fail(502, "Jira returned an unexpected response while verifying the credential")
	}
	return orgcreds.Identity{Account: clip(acct, 120)}, nil
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

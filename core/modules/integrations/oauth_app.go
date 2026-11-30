package integrations

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 瀏覽器授權(「使用 GitHub / GitLab / Google 登入」)要的 OAuth 應用程式:組織管理員自己註冊,client id 與 client secret
// 存成憑證種類 github_app、gitlab_app、gcp_app(加密、write-only、稽核;只有網頁登入的組織管理員能設定,omx_ token 不行)。
// 秘密是 JSON {"clientId":"…","clientSecret":"…"},GitLab 另可帶 "baseUrl"(應用程式註冊在哪一台;省略 = https://gitlab.com):
// client secret 與權杖只送到這一台,組織的 GitLab 網址和它不一樣就不能授權也不能用。
// 帳號顯示「client <client id>」(client id 不是機密)。平台沒有「只驗 client secret」的做法,所以存的時候只檢查格式。

// 憑證的種類
const (
	CredGitHubApp = "github_app"
	CredGitLabApp = "gitlab_app"
	CredGCPApp    = "gcp_app"
)

const (
	methodClientSecret = "client_secret"
	minClientSecretLen = 8
	maxClientSecretLen = 256
)

var clientIDRe = regexp.MustCompile(`^[A-Za-z0-9._\-]{4,200}$`)

type oauthApp struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	// BaseURL 只有 GitLab
	BaseURL string `json:"baseUrl,omitempty"`
}

func (oauthApp) String() string   { return "oauthApp{[redacted]}" }
func (oauthApp) GoString() string { return "oauthApp{[redacted]}" }

// oauthAppInvalidCode 應用程式憑證的格式錯誤:訊息是給 API 呼叫端的英文,網頁依 data.reason 顯示中文(web/src/server/credentials.ts)
const oauthAppInvalidCode = "oauthAppInvalid"

// parseOAuthApp 解出並檢查;錯誤不回顯輸入
func parseOAuthApp(kind, raw string) (oauthApp, error) {
	var a oauthApp
	bad := func(reason, why string) (oauthApp, error) {
		return oauthApp{}, &service.Error{Code: 400, Msg: `the credential must be JSON like {"clientId":"…","clientSecret":"…"} (` + why + `)`,
			Data: map[string]any{"code": oauthAppInvalidCode, "reason": reason}}
	}
	if !orgcreds.DecodeStrict(raw, &a) {
		return bad("format", "not valid JSON of that shape")
	}
	a.ClientID, a.ClientSecret, a.BaseURL = strings.TrimSpace(a.ClientID), strings.TrimSpace(a.ClientSecret), strings.TrimSpace(a.BaseURL)
	switch {
	case !clientIDRe.MatchString(a.ClientID):
		return bad("clientId", "clientId has unexpected characters or length")
	case kind == CredGitHubApp && !strings.HasPrefix(a.ClientID, "Iv"):
		// OAuth App 的授權要拿 repo scope 才讀得到私有 repo,那個 scope 可以寫入;只收權限可以限成唯讀的 GitHub App
		return bad("githubApp", "clientId must be the client id of a GitHub App (it starts with Iv); OAuth Apps are not supported because they cannot be limited to read access")
	case len(a.ClientSecret) < minClientSecretLen || len(a.ClientSecret) > maxClientSecretLen:
		return bad("secretLength", "clientSecret has an unexpected length")
	case strings.IndexFunc(a.ClientSecret, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
		return bad("secretChars", "clientSecret must not contain whitespace or control characters")
	}
	if kind != CredGitLabApp {
		if a.BaseURL != "" {
			return bad("baseUrlUnused", "baseUrl is only used for GitLab")
		}
		return a, nil
	}
	base, ok := oauthGitLabBase(a.BaseURL)
	if !ok {
		return bad("baseUrl", "baseUrl must be the https address of the GitLab server")
	}
	a.BaseURL = base
	return a, nil
}

// oauthGitLabBase 空字串 = gitlab.com;只收 https
func oauthGitLabBase(s string) (string, bool) {
	if strings.TrimSpace(s) == "" {
		return gitlabDefaultBase, true
	}
	base, ok := NormalizeGitLabBaseURL(s)
	return base, ok && strings.HasPrefix(base, "https://")
}

func oauthAppKind(id, label string) orgcreds.Kind {
	return orgcreds.Kind{ID: id, Label: label, Methods: []string{methodClientSecret}, WebOnly: true,
		Parse: func(_ string, in orgcreds.CredentialInput) (string, string, error) {
			raw, err := orgcreds.JSONInput(in)
			if err != nil {
				return "", "", err
			}
			a, err := parseOAuthApp(id, raw)
			if err != nil {
				return "", "", err
			}
			b, _ := json.Marshal(a)
			return string(b), "", nil
		},
		Verify: func(_ context.Context, _ orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
			a, err := parseOAuthApp(id, c.Secret)
			if err != nil {
				return orgcreds.Identity{}, err
			}
			return orgcreds.Identity{Account: "client " + a.ClientID}, nil
		}}
}

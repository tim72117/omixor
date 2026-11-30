package integrations

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"omixor-core/egress"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 這個模組擁有的憑證種類(github、gitlab、gcp),登記到核心的 orgcreds。
// 機制(加密、write-only、權限、稽核、路由)在 core/orgcreds;這裡只有「各平台怎麼檢查輸入、怎麼驗證」。
// 順序就是 GET …/integrations/credentials 回傳的順序。

const maxSAJSONLen = 16 << 10

// github、gitlab、gcp 另外有 method oauth(瀏覽器授權,oauth_*.go):不列在 Methods,所以通用的設定路由收不進來。
// *_app 是組織自己註冊的 OAuth 應用程式(oauth_app.go)
func init() {
	register := func(id, label, method string, parse func(string, orgcreds.CredentialInput) (string, string, error), verify orgcreds.VerifyFunc) {
		orgcreds.RegisterKind(orgcreds.Kind{ID: id, Label: label, Methods: []string{method}, Parse: parse,
			Verify: func(ctx context.Context, env orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
				if c.Method == orgcreds.MethodOAuth {
					return verifyOAuth(ctx, env, c)
				}
				return verify(ctx, env, c)
			},
			Prepare: prepareOAuth(id), Revoke: revokeOAuth(id)})
	}
	register(CredGitHub, "GitHub", "pat", parsePAT, verifyGitHub)
	register(CredGitLab, "GitLab", "pat", parsePAT, verifyGitLab)
	register(CredGCP, "Google Cloud", "service_account", parseServiceAccount, verifyGCP)
	orgcreds.RegisterKind(oauthAppKind(CredGitHubApp, "GitHub App"))
	orgcreds.RegisterKind(oauthAppKind(CredGitLabApp, "GitLab application"))
	orgcreds.RegisterKind(oauthAppKind(CredGCPApp, "Google OAuth client"))
}

func parsePAT(_ string, in orgcreds.CredentialInput) (string, string, error) {
	return orgcreds.ParseTokenInput(in)
}

// parseServiceAccount 最低限度的檢查(type、client_email、private_key);錯誤訊息不回顯內容。提示是服務帳戶 email
func parseServiceAccount(_ string, in orgcreds.CredentialInput) (secret, hint string, err error) {
	if strings.TrimSpace(in.Token) != "" {
		return "", "", service.Fail(400, "token is not used for gcp; use serviceAccountJson")
	}
	raw := []byte(in.ServiceAccountJSON)
	var asString string
	if json.Unmarshal(raw, &asString) == nil { // 也接受把 JSON 包成字串
		raw = []byte(asString)
	}
	raw = []byte(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || len(raw) > maxSAJSONLen {
		return "", "", service.Fail(400, "serviceAccountJson is required and must be under %d KiB", maxSAJSONLen>>10)
	}
	var sa struct {
		Type        string `json:"type"`
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
	}
	if json.Unmarshal(raw, &sa) != nil {
		return "", "", service.Fail(400, "serviceAccountJson is not a valid JSON object")
	}
	if sa.Type != "service_account" || strings.TrimSpace(sa.ClientEmail) == "" || strings.TrimSpace(sa.PrivateKey) == "" {
		return "", "", service.Fail(400, "serviceAccountJson must be a service account key (type service_account with client_email and private_key)")
	}
	return string(raw), sa.ClientEmail, nil
}

// ---- 驗證:env.Doer 有就用(測試、宿主注入),沒有就用模組維運設定建的 client ----

func verifyGitHub(ctx context.Context, env orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
	return githubVerifier{d: pickDoer(env, false)}.Verify(ctx, c, "")
}

// verifyGitLab 平台網址取組織設定的(自建站;沒設 = gitlab.com)
func verifyGitLab(ctx context.Context, env orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
	g, err := loadSettings(&Service{Svc: env.Svc}, env.Org, gitlabKind)
	if err != nil {
		return orgcreds.Identity{}, err
	}
	return gitlabVerifier{d: pickDoer(env, true)}.Verify(ctx, c, g.BaseURL)
}

// verifyGCP 用服務帳戶金鑰向 token 端點換 token;時鐘用核心的
func verifyGCP(ctx context.Context, env orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
	d := gcpDeps{Doer: pickDoer(env, false)}
	if env.Svc != nil {
		d.Now = func() time.Time { return env.Svc.NowTime().Time }
	}
	return newGCPVerifier(d).Verify(ctx, c, "")
}

func pickDoer(env orgcreds.VerifyEnv, gitlab bool) egress.Doer {
	if env.Doer != nil {
		return env.Doer
	}
	return configDoer(loadConfig(), gitlab)
}

// configDoer 模組維運設定(loadConfig)建的對外 client:GitLab 帶內網主機例外與自訂 CA,其他(GitHub、GCP)不放行。
// 同一份設定只建一次
var doers struct {
	sync.Mutex
	cfg      *Config
	gh, glab egress.Doer
}

func configDoer(c Config, gitlab bool) egress.Doer {
	doers.Lock()
	defer doers.Unlock()
	if cur := current.Load(); doers.gh == nil || doers.cfg != cur {
		doers.cfg = cur
		o := egress.Options{Transport: c.transport}
		doers.gh = newDoer(o)
		o.AllowedHosts, o.CAFile = c.AllowedHosts, c.GitLabCAFile
		doers.glab = newDoer(o)
	}
	if gitlab {
		return doers.glab
	}
	return doers.gh
}

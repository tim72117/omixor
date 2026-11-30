package facebook

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 第二個憑證種類 facebook_app:組織自己的 Meta 應用程式(App ID 與 App secret),只有「使用 Meta 登入」(login.go)會用到。
// 和專頁權杖一樣走 core/orgcreds(加密、write-only、組織管理員、稽核);沒設它不影響貼權杖的做法。
// 秘密是 JSON {"appId":"…","appSecret":"…"};帳號顯示「app <App ID>」(App ID 不是機密),App secret 不給提示。

// AppCredKind 憑證的種類
const AppCredKind = "facebook_app"

const methodAppSecret = "app_secret"

const (
	minAppSecretBytes = 16
	maxAppSecretBytes = 256
)

func init() {
	orgcreds.RegisterKind(orgcreds.Kind{ID: AppCredKind, Label: "Meta app", Methods: []string{methodAppSecret}, Parse: parseAppInput, Verify: verifyApp})
}

type appSecret struct {
	ID     string `json:"appId"`
	Secret string `json:"appSecret"`
}

// parseApp 解出並檢查 App ID 與 App secret;錯誤不回顯輸入
func parseApp(raw string) (appSecret, error) {
	var s appSecret
	bad := func(why string) (appSecret, error) {
		return appSecret{}, service.Fail(400, `the credential must be JSON like {"appId":"123456789","appSecret":"…"} (%s)`, why)
	}
	if !orgcreds.DecodeStrict(raw, &s) {
		return bad("not valid JSON of that shape")
	}
	s.ID, s.Secret = strings.TrimSpace(s.ID), strings.TrimSpace(s.Secret)
	switch {
	case !pageIDRe.MatchString(s.ID):
		return bad("appId must be numeric")
	case len(s.Secret) < minAppSecretBytes || len(s.Secret) > maxAppSecretBytes:
		return bad("appSecret has an unexpected length")
	case strings.IndexFunc(s.Secret, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
		return bad("appSecret must not contain whitespace or control characters")
	}
	return s, nil
}

func parseAppInput(_ string, in orgcreds.CredentialInput) (secret, hint string, err error) {
	raw, err := orgcreds.JSONInput(in)
	if err != nil {
		return "", "", err
	}
	s, err := parseApp(raw)
	if err != nil {
		return "", "", err
	}
	b, _ := json.Marshal(s)
	return string(b), "", nil
}

// verifyApp 用 client_credentials 換一次 app 權杖(換到的權杖丟掉):ID 與 secret 對不上就不存
func verifyApp(ctx context.Context, env orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
	s, err := parseApp(c.Secret)
	if err != nil {
		return orgcreds.Identity{}, err
	}
	version, now := "", time.Now
	if env.Svc != nil {
		set, err := docs{svc: env.Svc}.load(env.Org)
		if err != nil {
			return orgcreds.Identity{}, err
		}
		version = set.version()
		now = func() time.Time { return env.Svc.NowTime().Time }
	}
	g := newGraph(version, now)
	if env.Doer != nil {
		g.doer = env.Doer
	}
	ctx, cancel := context.WithTimeout(ctx, upstreamLimit)
	defer cancel()
	if _, err := g.oauthToken(ctx, s, url.Values{"grant_type": {"client_credentials"}}); err != nil {
		if ge, ok := asGraph(err); ok && !ge.limited {
			return orgcreds.Identity{}, orgcreds.Rejected("Meta", "HTTP "+strconv.Itoa(ge.Status))
		}
		return orgcreds.Identity{}, err
	}
	return orgcreds.Identity{Account: "app " + s.ID}, nil
}

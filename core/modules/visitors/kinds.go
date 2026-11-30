package visitors

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 這個模組擁有的憑證種類 visitors:網站後台的管理員 API token(Bearer)。機制(加密、write-only、權限、稽核、路由)在 core/orgcreds;
// 這裡只有「怎麼檢查輸入、怎麼驗證」。網站網址是組織設定(settings.go),要先設網址才能存憑證。

// CredKind 憑證的種類(對應 store 的 omixor_org_secrets.kind)
const CredKind = "visitors"

// methodBearer 貼上網站後台的管理員 API token
const methodBearer = "bearer"

func init() {
	orgcreds.RegisterKind(orgcreds.Kind{ID: CredKind, Label: "Website visitors", Methods: []string{methodBearer}, Parse: parseToken, Verify: verify})
}

func parseToken(_ string, in orgcreds.CredentialInput) (string, string, error) {
	return orgcreds.ParseTokenInput(in)
}

// verify 用憑證向網站後台讀一次最小範圍(30m)的統計:成功才存。帳號顯示網站的主機名稱(後台沒有「我是誰」的端點)
func verify(ctx context.Context, env orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
	s, err := docs{svc: env.Svc}.load(env.Org)
	if err != nil {
		return orgcreds.Identity{}, err
	}
	if !s.Configured() {
		return orgcreds.Identity{}, service.Fail(409, "set the website URL first (organization visitors settings), then save the credential")
	}
	d := env.Doer
	if d == nil {
		d = sharedDoer()
	}
	now := time.Now
	if env.Svc != nil {
		now = func() time.Time { return env.Svc.NowTime().Time }
	}
	if _, err := fetchOverview(ctx, d, now, s.BaseURL, c.Secret, "30m"); err != nil {
		if se, ok := asStatus(err); ok && (se.Status == 401 || se.Status == 403) {
			return orgcreds.Identity{}, orgcreds.Rejected("The website", "HTTP "+strconv.Itoa(se.Status))
		}
		return orgcreds.Identity{}, err
	}
	u, _ := url.Parse(s.BaseURL)
	return orgcreds.Identity{Account: u.Hostname()}, nil
}

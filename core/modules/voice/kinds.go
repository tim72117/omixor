package voice

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"omixor-core/egress"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 這個模組擁有的憑證種類 voice:網站後台的管理員 API token(Bearer),只用來發佈(PUT /api/admin/scripts)。
// 機制(加密、write-only、權限、稽核、路由)在 core/orgcreds;這裡只有「怎麼檢查輸入、怎麼驗證」。
// 網站網址是組織設定(settings.go),要先設網址才能存憑證。

// CredKind 憑證的種類(對應 store 的 omixor_org_secrets.kind)
const CredKind = "voice"

// methodBearer 貼上網站後台的管理員 API token
const methodBearer = "bearer"

func init() {
	orgcreds.RegisterKind(orgcreds.Kind{ID: CredKind, Label: "Narration publishing", Methods: []string{methodBearer}, Parse: parseToken, Verify: verify})
}

func parseToken(_ string, in orgcreds.CredentialInput) (string, string, error) {
	return orgcreds.ParseTokenInput(in)
}

// verifyPath 驗證用的唯讀探針:網站後台的統計(和「網站訪客」模組同一個管理員 token、同一個端點;只讀、不寫任何東西)。
// 只確認 token 是管理員(401 / 403 = 被拒);沒有為了驗證去寫腳本
const verifyPath = "/api/admin/overview?range=30m"

// verify 用憑證向網站後台讀一次最小範圍的統計:成功才存。帳號顯示網站的主機名稱(後台沒有「我是誰」的端點)
func verify(ctx context.Context, env orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
	s, err := docs{svc: env.Svc}.load(env.Org)
	if err != nil {
		return orgcreds.Identity{}, err
	}
	if !s.Configured() {
		return orgcreds.Identity{}, service.Fail(409, "set the website URL first (organization narration settings), then save the credential")
	}
	d := env.Doer
	if d == nil {
		d = sharedDoer()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.BaseURL+verifyPath, nil)
	if err != nil {
		return orgcreds.Identity{}, service.Fail(400, "invalid website URL")
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	req.Header.Set("Accept", "application/json")
	r, err := egress.Fetch(d, req)
	if err != nil {
		return orgcreds.Identity{}, service.Fail(http.StatusBadGateway, "%s", err.Error()) // egress 的公開句子(不含 token、query)
	}
	if !r.OK() {
		if r.Status == 401 || r.Status == 403 {
			return orgcreds.Identity{}, orgcreds.Rejected("The website", "HTTP "+strconv.Itoa(r.Status))
		}
		return orgcreds.Identity{}, newStatusErr(r.Status)
	}
	u, _ := url.Parse(s.BaseURL)
	return orgcreds.Identity{Account: u.Hostname()}, nil
}

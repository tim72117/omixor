package jira

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"omixor-core/egress"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// Jira REST API(v2)的呼叫層:憑證只送連線網址那一台主機(路徑一律是相對的;轉址由 core/egress 守門:換主機一律拿掉憑證標頭);
// 錯誤一律是對外安全的(不含憑證、query、上游回應內容;唯一例外是搜尋 400 帶 Jira 對 JQL 的說明,見 searchErr)。

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// session 一次讀取用的連線資訊(已通過權限與設定檢查)
type session struct {
	api, media egress.Doer
	base       *url.URL
	root       string // base 去掉結尾 / 的字串
	auth       string
	cloud      bool
}

// sessionFor 取組織的 Jira 設定與憑證,組出連線資訊。沒設網址 400、沒憑證 404(orgcreds.ErrNoCredential)
func (s *svc) sessionFor(ctx context.Context, org string, src orgcreds.TokenSource) (*session, error) {
	st, err := s.load(org)
	if err != nil {
		return nil, err
	}
	if st.BaseURL == "" {
		return nil, service.Fail(400, "Jira is not set up for this organization; an org admin must save the Jira URL and credential first")
	}
	cred, err := src.Token(ctx, org, CredKind)
	if err != nil {
		if errors.Is(err, orgcreds.ErrNoCredential) {
			return nil, service.Fail(404, "no Jira credential is configured for this organization; an org admin must save it first")
		}
		return nil, err
	}
	u, err := url.Parse(st.BaseURL)
	if err != nil {
		return nil, service.Fail(400, "the saved Jira URL is invalid; save it again")
	}
	api, media := configDoers(s.conf)
	return &session{api: api, media: media, base: u, root: st.BaseURL, auth: authHeader(cred), cloud: st.IsCloud}, nil
}

// source 取憑證的來源:核心 store 的密文用 Service.Secrets 解
func (s *svc) source() orgcreds.TokenSource {
	return orgcreds.StoreSource{Store: s.Svc.Store, Box: s.Svc.Secrets}
}

// statusErr 上游非 2xx 對外的錯誤:401/403 是憑證有問題(回 502,不要讓畫面以為使用者登出),404 與 429 照轉,其他 502
func statusErr(status int) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return service.Fail(502, "Jira rejected the stored credential (HTTP %d); an org admin must save the Jira credential again", status)
	case http.StatusNotFound:
		return service.Fail(404, "%s", egress.StatusError("Jira", status).Error())
	case http.StatusTooManyRequests:
		return service.Fail(429, "%s", egress.StatusError("Jira", status).Error())
	}
	return service.Fail(502, "%s", egress.StatusError("Jira", status).Error())
}

// get GET 一個相對路徑(/rest/api/2/…);連線失敗回 egress 的公開錯誤。2xx 以外原樣回傳 Response(呼叫端用 statusErr 或自己判斷)
func (c *session) get(ctx context.Context, path string, accept string) (*egress.Response, error) {
	return c.fetch(ctx, c.api, c.root+path, accept)
}

func (c *session) fetch(ctx context.Context, d egress.Doer, full, accept string) (*egress.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, full, nil)
	if err != nil {
		return nil, service.Fail(400, "invalid Jira request path")
	}
	req.Header.Set("Authorization", c.auth)
	req.Header.Set("Accept", accept)
	r, err := egress.Fetch(d, req)
	if err != nil {
		return nil, err
	}
	if rl := egress.ParseRateLimit(r.Status, r.Header, time.Now()); rl.Limited {
		r.Status = http.StatusTooManyRequests
	}
	return r, nil
}

var errFormat = service.Fail(502, "Jira returned an unexpected response format")

// getJSON GET 並把 JSON 解進 out;非 2xx 回 statusErr
func (c *session) getJSON(ctx context.Context, path string, out any) error {
	r, err := c.get(ctx, path, "application/json")
	if err != nil {
		return err
	}
	if !r.OK() {
		return statusErr(r.Status)
	}
	if json.Unmarshal(r.Body, out) != nil {
		return errFormat
	}
	return nil
}

// sameHostHTTPS 網址是 https 而且和連線網址同一主機與埠(附件只准從這裡下載與連結)
func (c *session) sameHostHTTPS(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || !egress.SameHost(u, c.base) {
		return "", false
	}
	return u.String(), true
}

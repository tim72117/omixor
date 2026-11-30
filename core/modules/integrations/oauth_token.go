package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"omixor-core/egress"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 瀏覽器授權取得的憑證(method = oauth):存放格式、取用時換新、重新驗證、撤銷。
//
// 明文是 oauthToken 的 JSON,和 PAT 一樣加密存在 store 的同一列(切換方式就是整列取代)。讀取器透過 Service.source()
// 拿到的 Cred 只有 access token。
//
// 換新(GitHub、GitLab 的 refresh token 用一次就換一個,同時兩個換新會讓授權作廢):
//   - 同一個組織 + 種類一次只有一個在換(orgcreds.LockToken,設定與刪除也拿同一把);拿到鎖之後重讀,別人換過就用新的
//   - 換新不跟著請求取消(平台可能已經作廢舊的,一定要把新的存下來)
//   - 只有平台明確說授權失效才標成要重新授權;連不上、5xx、限流不動憑證
//   - 只在單一程式內有效:server 只支援單一實例

const (
	// refreshSkew access token 剩不到這麼久就先換
	refreshSkew    = 5 * time.Minute
	refreshTimeout = 20 * time.Second
	saveAttempts   = 3
)

// oauthToken 一份授權
type oauthToken struct {
	ClientID       string    `json:"clientId"`
	BaseURL        string    `json:"baseUrl,omitempty"` // GitLab:簽發權杖的那一台,權杖只送到這裡
	Account        string    `json:"account,omitempty"`
	Access         string    `json:"accessToken,omitempty"`
	Refresh        string    `json:"refreshToken,omitempty"`
	Expires        time.Time `json:"expiresAt,omitzero"`
	RefreshExpires time.Time `json:"refreshExpiresAt,omitzero"`
	NeedsReauth    bool      `json:"needsReauth,omitempty"`
	// Unchecked 換新拿到的權杖還沒確認是唯讀:確認過之前不能用(只有 oauthProvider.recheck 的平台)
	Unchecked bool `json:"unchecked,omitempty"`
}

func (oauthToken) String() string   { return "oauthToken{[redacted]}" }
func (oauthToken) GoString() string { return "oauthToken{[redacted]}" }

func (t oauthToken) encode() string {
	b, _ := json.Marshal(t)
	return string(b)
}

func parseOAuthToken(secret string) (oauthToken, error) {
	var t oauthToken
	if json.Unmarshal([]byte(secret), &t) != nil || t.ClientID == "" {
		return oauthToken{}, errNeedsReauth
	}
	return t, nil
}

var (
	errNeedsReauth  = service.Fail(409, "%s", orgcreds.ReauthRequired)
	errNoOAuthApp   = service.Fail(409, "save the OAuth application client id and client secret first (application credential)")
	errOtherGitLab  = service.Fail(409, "the GitLab authorization belongs to a different GitLab server than the organization's GitLab URL; authorize again or restore the URL")
	errRefreshLater = service.Fail(502, "could not refresh the authorization with the platform; try again later")
)

func (s *Service) now() time.Time { return s.Svc.NowTime().Time }

// oauthDoer 授權用的對外 client(GitLab 帶內網主機例外與自訂 CA)。override 是測試與宿主注入的
func (s *Service) oauthDoer(pr *oauthProvider, override egress.Doer) egress.Doer {
	switch {
	case override != nil:
		return override
	case pr.gitlab:
		return newDoer(s.gitlabOptions())
	}
	return s.client()
}

func (s *Service) stored() orgcreds.StoreSource {
	return orgcreds.StoreSource{Store: s.Svc.Store, Box: s.Svc.Secrets}
}

// app 組織註冊的應用程式
func (s *Service) app(ctx context.Context, org string, pr *oauthProvider) (oauthApp, error) {
	return appFrom(ctx, s.stored(), org, pr)
}

func appFrom(ctx context.Context, src orgcreds.TokenSource, org string, pr *oauthProvider) (oauthApp, error) {
	c, err := src.Token(ctx, org, pr.appKind)
	if errors.Is(err, orgcreds.ErrNoCredential) {
		return oauthApp{}, errNoOAuthApp
	}
	if err != nil {
		return oauthApp{}, err
	}
	return parseOAuthApp(pr.appKind, c.Secret)
}

// gitlabServer 組織目前設定的 GitLab(沒設 = gitlab.com)
func (s *Service) gitlabServer(org string) (string, error) {
	g, err := loadSettings(s, org, gitlabKind)
	if err != nil {
		return "", err
	}
	base, ok := oauthGitLabBase(g.BaseURL)
	if !ok {
		return "", service.Fail(409, "the organization's GitLab URL must be an https URL")
	}
	return base, nil
}

// oauthSource 讀取器用的憑證來源:PAT、服務帳戶金鑰原樣;瀏覽器授權的給 access token(需要時先換新)
type oauthSource struct{ s *Service }

func (o oauthSource) Token(ctx context.Context, org, kind string) (Cred, error) {
	c, err := o.s.stored().Token(ctx, org, kind)
	pr := oauthProviders[kind]
	if err != nil || pr == nil || c.Method != orgcreds.MethodOAuth {
		return c, err
	}
	out := Cred{Kind: kind, Method: orgcreds.MethodOAuth} // 失敗時也帶 method,呼叫端知道是哪種憑證
	t, err := o.s.accessToken(ctx, org, pr, c, false, nil)
	if err != nil {
		return out, err
	}
	out.Secret = t.Access
	return out, nil
}

// usable 不用換新就能用的狀態;要重新授權或換了 GitLab 主機回錯誤
func (s *Service) usable(org string, pr *oauthProvider, secret string) (oauthToken, error) {
	t, err := parseOAuthToken(secret)
	if err != nil {
		return t, err
	}
	if t.NeedsReauth {
		return t, errNeedsReauth
	}
	if pr.gitlab {
		base, err := s.gitlabServer(org)
		if err != nil {
			return t, err
		}
		if !strings.EqualFold(base, t.BaseURL) {
			return t, errOtherGitLab
		}
	}
	return t, nil
}

// accessToken c 是剛讀到的憑證。force = 就算還沒過期也換(重新驗證用)
func (s *Service) accessToken(ctx context.Context, org string, pr *oauthProvider, c Cred, force bool, override egress.Doer) (oauthToken, error) {
	t, err := s.usable(org, pr, c.Secret)
	if err != nil || (!force && !t.Unchecked && s.now().Add(refreshSkew).Before(t.Expires)) {
		return t, err
	}
	unlock := orgcreds.LockToken(org, pr.kind)
	defer unlock()
	cur, err := s.stored().Token(ctx, org, pr.kind)
	if err != nil {
		return oauthToken{}, err
	}
	if cur.Method != orgcreds.MethodOAuth { // 等鎖的期間換成 PAT 或金鑰了
		return oauthToken{}, service.Fail(409, "the credential was just changed; try again")
	}
	t, err = s.usable(org, pr, cur.Secret)
	changed := cur.Secret != c.Secret // 別人剛換過(或重新授權了)
	if err != nil {
		return t, err
	}
	if s.now().Add(refreshSkew).Before(t.Expires) && (changed || !force) {
		if !t.Unchecked {
			return t, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
		defer cancel()
		return s.confirm(ctx, org, pr, cur.Secret, t, override)
	}
	return s.refresh(ctx, org, pr, cur.Secret, t, force, override)
}

// refresh 向平台換新並存起來(呼叫端拿著 LockToken)。secret 是目前存的明文
func (s *Service) refresh(ctx context.Context, org string, pr *oauthProvider, secret string, t oauthToken, force bool, override egress.Doer) (oauthToken, error) {
	app, err := s.app(ctx, org, pr)
	if err != nil {
		return oauthToken{}, err
	}
	now := s.now()
	if app.ClientID != t.ClientID || app.BaseURL != t.BaseURL || (!t.RefreshExpires.IsZero() && !now.Before(t.RefreshExpires)) {
		return s.markReauth(org, pr, secret, t)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
	defer cancel()
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.Refresh}, "client_id": {app.ClientID}, "client_secret": {app.ClientSecret}}
	r, err := tokenCall(ctx, s.oauthDoer(pr, override), pr.tokenURL(t.BaseURL), form)
	var rejected *grantError
	if errors.As(err, &rejected) && rejected.dead() {
		return s.markReauth(org, pr, secret, t)
	}
	if err == nil && r.Scope != "" && pr.checkGrant(r) != nil {
		return s.markReauth(org, pr, secret, t)
	}
	var next oauthToken
	if err == nil {
		next, err = r.token(now, t)
	}
	if err != nil {
		slog.Warn("refreshing the authorization failed", "org", org, "kind", pr.kind, "reason", refreshReason(err))
		if !force && !t.Unchecked && now.Before(t.Expires) { // 舊的還能用
			return t, nil
		}
		if rejected != nil {
			return oauthToken{}, service.Fail(502, "%s refused to refresh the authorization (%s); check the application client id and secret", pr.platform, rejected.Code)
		}
		return oauthToken{}, errRefreshLater
	}
	next.Unchecked = pr.recheck != nil
	if err := s.save(org, pr, secret, next.encode(), ""); err != nil { // 舊的 refresh token 已經作廢,先存下來
		return next, err
	}
	if !next.Unchecked {
		return next, nil
	}
	return s.confirm(ctx, org, pr, next.encode(), next, override)
}

// confirm 確認換新拿到的權杖仍然只有讀取權限(App 的權限授權之後可能被改大)。超過就丟掉、要重新授權;
// 暫時查不到就保持 Unchecked(不給用),下次再查。呼叫端拿著 LockToken,secret 是目前存的明文
func (s *Service) confirm(ctx context.Context, org string, pr *oauthProvider, secret string, t oauthToken, override egress.Doer) (oauthToken, error) {
	err := pr.recheck(ctx, s.oauthDoer(pr, override), t.BaseURL, t.Access)
	if errors.Is(err, errExcessAccess) {
		slog.Warn("the authorization now grants more than read-only access", "org", org, "kind", pr.kind)
		return s.markReauth(org, pr, secret, t)
	}
	if err != nil {
		slog.Warn("checking the refreshed authorization failed", "org", org, "kind", pr.kind, "reason", refreshReason(err))
		return oauthToken{}, errRefreshLater
	}
	t.Unchecked = false
	return t, s.save(org, pr, secret, t.encode(), "")
}

// refreshReason 給 log 的原因:只有固定代碼或公開句子
func refreshReason(err error) string {
	var rejected *grantError
	if errors.As(err, &rejected) {
		return rejected.Code
	}
	return orgcreds.PublicMessage(err)
}

// save 把換好的結果存回去;資料庫暫時失敗多試幾次(舊的 refresh token 可能已經作廢)
func (s *Service) save(org string, pr *oauthProvider, expect, next, checkError string) error {
	creds := orgcreds.New(s.Svc)
	var err error
	for i := range saveAttempts {
		if i > 0 {
			time.Sleep(time.Duration(i) * 200 * time.Millisecond)
		}
		if _, err = creds.Rotate(org, pr.kind, expect, next, checkError); err == nil {
			return nil
		}
	}
	slog.Error("cannot store the refreshed authorization", "org", org, "kind", pr.kind)
	return service.Fail(500, "cannot store the refreshed authorization")
}

// markReauth 丟掉權杖,狀態改成要重新授權
func (s *Service) markReauth(org string, pr *oauthProvider, secret string, t oauthToken) (oauthToken, error) {
	dead := oauthToken{ClientID: t.ClientID, BaseURL: t.BaseURL, Account: t.Account, NeedsReauth: true}
	if err := s.save(org, pr, secret, dead.encode(), orgcreds.ReauthRequired); err != nil {
		return oauthToken{}, err
	}
	return oauthToken{}, errNeedsReauth
}

// ---- 掛在憑證種類上的掛勾(kinds.go) ----

// prepareOAuth 重新驗證之前換一次新權杖:確認授權還在
func prepareOAuth(kind string) func(context.Context, orgcreds.VerifyEnv) error {
	return func(ctx context.Context, env orgcreds.VerifyEnv) error {
		s := For(env.Svc)
		c, err := s.stored().Token(ctx, env.Org, kind)
		if err != nil || c.Method != orgcreds.MethodOAuth {
			return nil // 讀不到的錯誤由之後的驗證流程回報
		}
		_, err = s.accessToken(ctx, env.Org, oauthProviders[kind], c, true, env.Doer)
		return err
	}
}

// verifyOAuth 重新驗證瀏覽器授權的憑證(換新由 prepareOAuth 做過了)
func verifyOAuth(ctx context.Context, env orgcreds.VerifyEnv, c Cred) (Identity, error) {
	pr := oauthProviders[c.Kind]
	s := For(env.Svc)
	t, err := s.usable(env.Org, pr, c.Secret)
	if err != nil {
		return Identity{}, err
	}
	return pr.identify(ctx, s.oauthDoer(pr, env.Doer), t.BaseURL, t.Access)
}

// revokeOAuth 憑證被刪掉或換掉之後撤銷舊的授權。同一個帳號重新授權不撤銷:有些平台的撤銷會連新的一起作廢
func revokeOAuth(kind string) func(context.Context, orgcreds.VerifyEnv, Cred, *Cred) (bool, error) {
	return func(ctx context.Context, env orgcreds.VerifyEnv, old Cred, next *Cred) (bool, error) {
		if old.Method != orgcreds.MethodOAuth {
			return false, nil
		}
		t, err := parseOAuthToken(old.Secret)
		if err != nil || t.NeedsReauth {
			return false, nil
		}
		if next != nil && next.Method == orgcreds.MethodOAuth {
			if n, err := parseOAuthToken(next.Secret); err == nil && sameGrant(n, t) {
				return false, nil
			}
		}
		pr, s := oauthProviders[kind], For(env.Svc)
		if s.grantHeld(ctx, kind, t, env.Org) {
			return false, nil
		}
		var apps orgcreds.TokenSource = s.stored()
		if env.Creds != nil {
			apps = env.Creds
		}
		err = s.revokeToken(ctx, apps, env.Org, pr, t, s.oauthDoer(pr, env.Doer))
		if err != nil {
			slog.Warn("revoking the authorization failed", "org", env.Org, "kind", kind, "reason", orgcreds.PublicMessage(err))
		}
		return true, err
	}
}

// sameGrant 兩份權杖是不是平台上的同一個授權(同一個應用程式、同一台、同一個帳號):撤銷其中一份可能讓另一份失效
func sameGrant(a, b oauthToken) bool {
	return a.ClientID == b.ClientID && strings.EqualFold(a.BaseURL, b.BaseURL) && strings.EqualFold(a.Account, b.Account)
}

// grantHeld 除了 except 以外(空字串 = 全部組織都算),還有沒有組織的憑證是同一個授權。查不出來當作有(寧可不撤銷);
// 解不開的憑證本來就不能用,不算
func (s *Service) grantHeld(ctx context.Context, kind string, t oauthToken, except string) bool {
	refs, err := s.Svc.Store.ListOrgSecretRefs()
	if err != nil {
		return true
	}
	for _, r := range refs {
		if r.Kind != kind || r.Org == except {
			continue
		}
		c, err := s.stored().Token(ctx, r.Org, kind)
		var unreadable *service.Error
		switch {
		case errors.As(err, &unreadable):
			continue
		case err != nil:
			return true
		case c.Method != orgcreds.MethodOAuth:
			continue
		}
		if o, err := parseOAuthToken(c.Secret); err == nil && !o.NeedsReauth && sameGrant(o, t) {
			return true
		}
	}
	return false
}

// dropIssued 拿到了但存不進去的權杖:撤銷。只撤這一份的平台(discard)直接撤;撤銷會連整個授權作廢的,
// 沒有任何組織(含自己原本存的)在用同一個授權才撤
func (s *Service) dropIssued(ctx context.Context, pr *oauthProvider, app oauthApp, t oauthToken) {
	drop := pr.discard
	if drop == nil {
		if s.grantHeld(ctx, pr.kind, t, "") {
			return
		}
		drop = pr.revoke
	}
	if err := drop(ctx, s.oauthDoer(pr, nil), app, t); err != nil {
		slog.Warn("revoking the unsaved authorization failed", "kind", pr.kind, "reason", orgcreds.PublicMessage(err))
	}
}

func (s *Service) revokeToken(ctx context.Context, apps orgcreds.TokenSource, org string, pr *oauthProvider, t oauthToken, d egress.Doer) error {
	var app oauthApp
	if pr.revokeNeedsApp {
		a, err := appFrom(ctx, apps, org, pr)
		if err != nil {
			return err
		}
		if a.ClientID != t.ClientID || a.BaseURL != t.BaseURL {
			return errNoOAuthApp
		}
		app = a
	}
	// GitHub 撤銷要拿還沒過期的 access token:過期了先換一次(換到的不存)
	if pr.kind == CredGitHub && !s.now().Before(t.Expires) {
		r, err := tokenCall(ctx, d, pr.tokenURL(t.BaseURL), url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.Refresh}, "client_id": {app.ClientID}, "client_secret": {app.ClientSecret}})
		if err != nil {
			return err
		}
		t.Access = r.AccessToken
	}
	return pr.revoke(ctx, d, app, t)
}

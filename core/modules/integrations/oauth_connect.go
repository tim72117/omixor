package integrations

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"omixor-core/connectflow"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/orgcreds"
	"omixor-core/pkce"
	"omixor-core/rnd"
	"omixor-core/service"
)

// 瀏覽器授權的流程與路由(kind = github、gitlab、gcp)。state、綁定 cookie、一次性交易、網頁登入的管理員門檻在 core/connectflow;
// 平台的差異在 oauth_provider.go;權杖的存放、換新、撤銷在 oauth_token.go。貼 PAT / 服務帳戶金鑰的做法照舊,兩者存同一列。
//
//	GET  /api/orgs/{org}/integrations/connect/{kind}         {available, redirectUri, pending}(網頁登入的組織管理員)
//	POST /api/orgs/{org}/integrations/connect/{kind}         → {url}:授權頁網址,同時設綁定 cookie
//	POST /api/orgs/{org}/integrations/connect/{kind}/finish  → 憑證狀態:換權杖、確認唯讀、存起來
//	GET  /api/integrations/{kind}/oauth/callback             平台導回來(不用登入);轉回畫面,結果是固定代碼 <kind>_connect=ok|denied|expired
//
// 中斷連線 = 刪除憑證(核心的 credentials/{kind}/delete),會順便向平台撤銷。

// connectData 一次授權記到完成時的資料
type connectData struct {
	redirectURI, verifier, clientID, baseURL string
}

type connector struct {
	s     *Service
	flows map[string]*connectflow.Flow[connectData]
}

// connectReturn 回呼之後導回的畫面(server 的 /console/):GitHub、GitLab 是設定 › 程式碼倉庫,GCP 是伺服器與服務
var connectReturn = map[string]string{
	CredGitHub: "/console/#/settings/repos?github_connect=",
	CredGitLab: "/console/#/settings/repos?gitlab_connect=",
	CredGCP:    "/console/#/infrastructure?gcp_connect=",
}

func connectCallbackPath(kind string) string {
	return "/api/integrations/" + kind + "/oauth/callback"
}

func newConnector(s *Service) *connector {
	c := &connector{s: s, flows: map[string]*connectflow.Flow[connectData]{}}
	for kind, pr := range oauthProviders {
		c.flows[kind] = &connectflow.Flow[connectData]{Label: pr.platform, Cookie: "omx_" + kind + "_connect",
			CallbackPath: connectCallbackPath(kind), ReturnURL: connectReturn[kind]}
	}
	return c
}

var errConnectKind = service.Fail(404, "browser authorization is not available for this credential kind")

// gate 認得的種類,而且是網頁登入的組織管理員
func (c *connector) gate(p *model.Principal, org, kind string) (*oauthProvider, *connectflow.Flow[connectData], error) {
	pr := oauthProviders[kind]
	if pr == nil {
		return nil, nil, errConnectKind
	}
	if err := connectflow.RequireAdmin(c.s.Svc, p, org, "Log in with "+pr.platform); err != nil {
		return nil, nil, err
	}
	return pr, c.flows[kind], nil
}

// ConnectStatus 畫面用:能不能用、回呼網址(要填到平台)、有沒有等著完成的授權
type ConnectStatus struct {
	Available   bool   `json:"available"`
	RedirectURI string `json:"redirectUri"`
	Pending     bool   `json:"pending"`
}

func (c *connector) status(p *model.Principal, org, kind, binding string) (*ConnectStatus, error) {
	_, f, err := c.gate(p, org, kind)
	if err != nil {
		return nil, err
	}
	uri := f.RedirectURI()
	return &ConnectStatus{Available: uri != "", RedirectURI: uri, Pending: f.Ready(c.s.now(), org, p.User.ID, binding)}, nil
}

// start 回傳授權頁網址與要放進綁定 cookie 的值
func (c *connector) start(ctx context.Context, p *model.Principal, org, kind string) (authURL, binding string, err error) {
	pr, f, err := c.gate(p, org, kind)
	if err != nil {
		return "", "", err
	}
	uri := f.RedirectURI()
	if uri == "" {
		return "", "", service.Fail(409, "Log in with %s is unavailable: the server operator must set OMIXOR_PUBLIC_URL to the https address of this server", pr.platform)
	}
	if c.s.Svc.Secrets == nil {
		return "", "", orgcreds.ErrNoKey
	}
	app, err := c.s.app(ctx, org, pr)
	if err != nil {
		return "", "", err
	}
	if pr.gitlab {
		base, err := c.s.gitlabServer(org)
		if err != nil {
			return "", "", err
		}
		if !strings.EqualFold(base, app.BaseURL) {
			return "", "", service.Fail(409, "the GitLab application is registered for a different server than the organization's GitLab URL; make them match first")
		}
	}
	verifier, err := rnd.URLSafe(48)
	if err != nil {
		return "", "", err
	}
	state, binding, err := f.Start(c.s.now(), org, p.User.ID, connectData{redirectURI: uri, verifier: verifier, clientID: app.ClientID, baseURL: app.BaseURL})
	if err != nil {
		return "", "", err
	}
	q := url.Values{"client_id": {app.ClientID}, "redirect_uri": {uri}, "state": {state}, "response_type": {"code"},
		"code_challenge": {pkce.Challenge(verifier)}, "code_challenge_method": {"S256"}}
	for k, v := range pr.authParams {
		q[k] = v
	}
	return pr.authorizeURL(app.BaseURL) + "?" + q.Encode(), binding, nil
}

// finish 授權碼換權杖、確認唯讀與帳號、存成組織的憑證(整列取代原本的 PAT 或金鑰)
func (c *connector) finish(ctx context.Context, p *model.Principal, org, kind, binding string) (*orgcreds.CredentialView, error) {
	pr, f, err := c.gate(p, org, kind)
	if err != nil {
		return nil, err
	}
	code, tx, ok := f.Take(c.s.now(), org, p.User.ID, binding)
	if !ok {
		return nil, service.Fail(409, "the %s login expired, was already used or was started in another browser; start it again", pr.platform)
	}
	app, err := c.s.app(ctx, org, pr)
	if err != nil {
		return nil, err
	}
	if app.ClientID != tx.clientID || app.BaseURL != tx.baseURL {
		return nil, service.Fail(409, "the %s application changed during the login; start it again", pr.platform)
	}
	// 換到權杖之後一定要走完(存起來或撤銷),不跟著請求取消
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*refreshTimeout)
	defer cancel()
	t, id, err := c.exchange(ctx, pr, app, code, tx)
	if err != nil {
		return nil, err
	}
	v, err := orgcreds.New(c.s.Svc).StoreIssued(ctx, p, org, kind, orgcreds.Issued{Method: orgcreds.MethodOAuth, Secret: t.encode(), Account: id.Account, Scopes: id.Scopes})
	if err != nil {
		c.s.dropIssued(ctx, pr, app, t)
	}
	return v, err
}

func (c *connector) exchange(ctx context.Context, pr *oauthProvider, app oauthApp, code string, tx connectData) (oauthToken, Identity, error) {
	d := c.s.oauthDoer(pr, nil)
	r, err := tokenCall(ctx, d, pr.tokenURL(app.BaseURL), url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {tx.redirectURI},
		"client_id": {app.ClientID}, "client_secret": {app.ClientSecret}, "code_verifier": {tx.verifier}})
	var rejected *grantError
	if errors.As(err, &rejected) {
		return oauthToken{}, Identity{}, service.Fail(502, "%s rejected the login (%s). Check the client id, client secret and callback URL, then start again", pr.platform, rejected.Code)
	}
	if err != nil {
		return oauthToken{}, Identity{}, err
	}
	raw := oauthToken{ClientID: app.ClientID, BaseURL: app.BaseURL, Access: r.AccessToken, Refresh: r.RefreshToken}
	t, id, err := func() (oauthToken, Identity, error) {
		if err := pr.checkGrant(r); err != nil {
			return oauthToken{}, Identity{}, err
		}
		t, err := r.token(c.s.now(), oauthToken{ClientID: app.ClientID, BaseURL: app.BaseURL})
		if err != nil {
			return oauthToken{}, Identity{}, err
		}
		id, err := pr.identify(ctx, d, app.BaseURL, t.Access)
		t.Account = id.Account
		return t, id, err
	}()
	if err != nil && pr.discard != nil {
		_ = pr.discard(ctx, d, app, raw) // 不收的權杖盡量撤銷
	}
	return t, id, err
}

func connectRoutes(mux *http.ServeMux, a module.API, c *connector) {
	const base = "/api/orgs/{org}/integrations/connect/{kind}"
	// flow 綁定 cookie 屬於哪個流程;不認得的種類由 service 回 404
	flow := func(r *http.Request) *connectflow.Flow[connectData] { return c.flows[r.PathValue("kind")] }
	binding := func(r *http.Request) string {
		if f := flow(r); f != nil {
			return f.Binding(r)
		}
		return ""
	}
	mux.HandleFunc("GET "+base, a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		v, err := c.status(p, r.PathValue("org"), r.PathValue("kind"), binding(r))
		a.Reply(w, v, err)
	}))
	mux.HandleFunc("POST "+base, a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		authURL, value, err := c.start(r.Context(), p, r.PathValue("org"), r.PathValue("kind"))
		if err != nil {
			a.Reply(w, nil, err)
			return
		}
		flow(r).SetCookie(w, value)
		a.Reply(w, map[string]any{"url": authURL}, nil)
	}))
	mux.HandleFunc("POST "+base+"/finish", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		v, err := c.finish(r.Context(), p, r.PathValue("org"), r.PathValue("kind"), binding(r))
		if err == nil {
			flow(r).SetCookie(w, "")
		}
		a.Reply(w, v, err)
	}))
	for kind, f := range c.flows {
		mux.HandleFunc("GET "+connectCallbackPath(kind), f.Callback(c.s.now))
	}
}

package facebook

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"

	"omixor-core/connectflow"
	"omixor-core/model"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 「使用 Meta 登入」:用 OAuth 授權碼取得各專頁的 Page access token,存進和貼權杖完全相同的 facebook 憑證(整份取代)。
// 貼權杖的做法照舊;不設 Meta 應用程式(facebook_app)就沒有這條路。
//
// 維運者要做的事:設 OMIXOR_PUBLIC_URL(https;本機位址可用 http)。回呼網址固定是 <OMIXOR_PUBLIC_URL>/api/integrations/facebook/oauth/callback,
// 不收任何呼叫端給的回呼網址。
//
// 組織管理員在 Meta 要做的事(developers.facebook.com):
//  1. 建立應用程式(類型 Business),加入 Facebook Login 產品
//  2. Facebook Login › 設定:Client OAuth Login 與 Web OAuth Login 打開、Use Strict Mode 打開,
//     Valid OAuth Redirect URIs 填上面的回呼網址(畫面上會顯示)
//  3. 權限 pages_show_list、pages_read_engagement、pages_manage_posts、read_insights:
//     只給應用程式的管理員、開發者、測試者用時是 Standard Access,不用審查;給其他人用要 App Review 取得 Advanced Access 並把應用程式切到 Live
//  4. 「Require App Secret」保持關閉(呼叫 Graph 時不帶 appsecret_proof)
//  5. App settings › Basic 的 App ID 與 App secret,貼到畫面的「Meta 應用程式」憑證
//
// 流程(三步都不把任何權杖、App secret、授權碼回給瀏覽器;state、綁定 cookie、一次性交易的共用零件在 core/connectflow):
//
//	Start    網頁登入的組織管理員 → 一次性 state + 瀏覽器綁定 cookie(10 分鐘),回傳 Meta 的授權頁網址
//	Receive  Meta 導回來的回呼(沒有登入身分:session cookie 是 SameSite=Strict)。只在 state 與綁定 cookie 都對上時記下授權碼,不做任何寫入
//	Finish   網頁登入的組織管理員按「完成連線」(有 session、CSRF、權限檢查)→ 換長期權杖 → /me/accounts → 存憑證(核心再驗一次並稽核)

const (
	// callbackPath 回呼路徑(固定;不在 /api/orgs/ 底下,因為 Meta 只認一個完全相同的網址)
	callbackPath = "/api/integrations/facebook/oauth/callback"
	// loginScopes 要的權限
	loginScopes = "pages_show_list,pages_read_engagement,pages_manage_posts,read_insights"
	// dialogHost 授權頁(使用者的瀏覽器整頁導過去;伺服器不連它)
	dialogHost = "https://www.facebook.com"
	// maxAccountPages /me/accounts 最多讀幾頁(每頁 50)
	maxAccountPages = 4
)

// redirectURI 要填到 Meta 的回呼網址;沒設對外網址是空字串
func (a *app) redirectURI() string { return a.logins.RedirectURI() }

// metaTx 一次 Meta 登入記到完成時的資料:開始時用的回呼網址與版本(換權杖要用同一組)
type metaTx struct{ redirectURI, version string }

var (
	errNoPublicURL  = service.Fail(409, "Log in with Meta is unavailable: the server operator must set OMIXOR_PUBLIC_URL to the https address of this server")
	errNoApp        = service.Fail(409, "save the Meta app id and app secret first (Meta app credential)")
	errLoginExpired = service.Fail(409, "the Meta login expired, was already used or was started in another browser; start Log in with Meta again")
	errNoPages      = service.Fail(409, "Meta returned no Page you can manage; start again and select the Pages in the Meta dialog")
	errTooMany      = service.Fail(409, "Meta returned more than %d Pages; start again and select fewer Pages in the Meta dialog", maxPages)
)

// requireWebAdmin 只有網頁登入的組織管理員(omx_ token、OAuth、角色一律 403)
func (a *app) requireWebAdmin(p *model.Principal, org string) error {
	return connectflow.RequireAdmin(a.svc, p, org, "Log in with Meta")
}

// LoginStatus 畫面用:能不能用、回呼網址(要填到 Meta)、有沒有等著完成的登入
type LoginStatus struct {
	Available   bool   `json:"available"`
	RedirectURI string `json:"redirectUri"`
	Pending     bool   `json:"pending"`
}

// LoginStatus binding 是請求帶的綁定 cookie
func (a *app) LoginStatus(p *model.Principal, org, binding string) (*LoginStatus, error) {
	if err := a.requireWebAdmin(p, org); err != nil {
		return nil, err
	}
	uri := a.redirectURI()
	return &LoginStatus{Available: uri != "", RedirectURI: uri, Pending: a.logins.Ready(a.now(), org, p.User.ID, binding)}, nil
}

func (a *app) appCredential(ctx context.Context, org string) (appSecret, error) {
	cred, err := a.creds.Token(ctx, org, AppCredKind)
	if errors.Is(err, orgcreds.ErrNoCredential) {
		return appSecret{}, errNoApp
	}
	if err != nil {
		return appSecret{}, err
	}
	return parseApp(cred.Secret)
}

// StartLogin 回傳授權頁網址與要放進綁定 cookie 的值
func (a *app) StartLogin(ctx context.Context, p *model.Principal, org string) (authURL, binding string, err error) {
	if err := a.requireWebAdmin(p, org); err != nil {
		return "", "", err
	}
	uri := a.redirectURI()
	if uri == "" {
		return "", "", errNoPublicURL
	}
	cred, err := a.appCredential(ctx, org)
	if err != nil {
		return "", "", err
	}
	set, err := a.docs.load(org)
	if err != nil {
		return "", "", err
	}
	state, binding, err := a.logins.Start(a.now(), org, p.User.ID, metaTx{redirectURI: uri, version: set.version()})
	if err != nil {
		return "", "", err
	}
	q := url.Values{"client_id": {cred.ID}, "redirect_uri": {uri}, "state": {state}, "response_type": {"code"}, "scope": {loginScopes}}
	return dialogHost + "/" + set.version() + "/dialog/oauth?" + q.Encode(), binding, nil
}

// LoginResult 完成連線存進憑證的專頁(不含權杖)
type LoginResult struct {
	Pages []PageRef `json:"pages"`
}

// FinishLogin 用授權碼換各專頁的權杖並存成組織的 facebook 憑證
func (a *app) FinishLogin(ctx context.Context, p *model.Principal, org, binding string) (*LoginResult, error) {
	if err := a.requireWebAdmin(p, org); err != nil {
		return nil, err
	}
	code, tx, ok := a.logins.Take(a.now(), org, p.User.ID, binding)
	if !ok {
		return nil, errLoginExpired
	}
	cred, err := a.appCredential(ctx, org)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, upstreamLimit)
	defer cancel()
	g := newGraph(tx.version, a.now)
	pages, refs, err := g.managedPages(ctx, cred, code, tx.redirectURI)
	if err != nil {
		return nil, loginError(err)
	}
	secret, err := json.Marshal(credSecret{Pages: pages})
	if err != nil {
		return nil, err
	}
	in := orgcreds.CredentialInput{Method: methodPageTokens, ServiceAccountJSON: secret}
	if _, err := orgcreds.New(a.svc).SetCredential(ctx, p, org, CredKind, in); err != nil {
		return nil, err
	}
	a.dropOrg(org)
	a.svc.Audit(p, "integration.facebook.connect", org, map[string]any{"pages": len(pages)})
	return &LoginResult{Pages: refs}, nil
}

// loginError Graph 的拒絕換成固定句子(上游的說明可能回顯授權碼之類的內容);限流與連線問題原樣(本來就能對外)
func loginError(err error) error {
	if ge, ok := asGraph(err); ok && !ge.limited {
		return service.Fail(502, "Meta rejected the login (code %d). Check the app id, app secret and redirect URI, then start Log in with Meta again", ge.Code)
	}
	return err
}

// oauthToken GET /oauth/access_token(Meta 規定用 query;egress 的錯誤與 log 不帶 query)。回傳換到的權杖
func (g graph) oauthToken(ctx context.Context, cred appSecret, params url.Values) (string, error) {
	params.Set("client_id", cred.ID)
	params.Set("client_secret", cred.Secret)
	obj, err := g.get(ctx, "", "/oauth/access_token", params)
	if err != nil {
		return "", err
	}
	if tok := jStr(obj["access_token"]); tok != "" {
		return tok, nil
	}
	return "", errFormat
}

// managedPages 授權碼 → 短期使用者權杖 → 長期使用者權杖(從它拿到的專頁權杖不會過期)→ /me/accounts。
// 使用者權杖用完就丟,不存
func (g graph) managedPages(ctx context.Context, cred appSecret, code, redirect string) ([]credPage, []PageRef, error) {
	short, err := g.oauthToken(ctx, cred, url.Values{"code": {code}, "redirect_uri": {redirect}})
	if err != nil {
		return nil, nil, err
	}
	long, err := g.oauthToken(ctx, cred, url.Values{"grant_type": {"fb_exchange_token"}, "fb_exchange_token": {short}})
	if err != nil {
		return nil, nil, err
	}
	list, err := g.getAll(ctx, long, "/me/accounts", url.Values{"fields": {"id,name,access_token"}, "limit": {"50"}}, maxAccountPages, 0)
	if err != nil {
		return nil, nil, err
	}
	return pagesFromAccounts(list)
}

// pagesFromAccounts 取出有權杖的專頁(沒有權杖 = 使用者對那個專頁沒有足夠的角色,略過)
func pagesFromAccounts(list []map[string]any) ([]credPage, []PageRef, error) {
	pages, refs := []credPage{}, []PageRef{}
	seen := map[string]bool{}
	for _, d := range list {
		id, token := jStr(d["id"]), jStr(d["access_token"])
		if !pageIDRe.MatchString(id) || token == "" || seen[id] {
			continue
		}
		seen[id] = true
		name, err := cleanName(jStr(d["name"]))
		if err != nil {
			name = ""
		}
		pages = append(pages, credPage{ID: id, Token: token})
		refs = append(refs, PageRef{ID: id, Name: name})
	}
	switch {
	case len(pages) == 0:
		return nil, nil, errNoPages
	case len(pages) > maxPages:
		return nil, nil, errTooMany
	}
	return pages, refs, nil
}

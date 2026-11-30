package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"omixor-core/egress"
	"omixor-core/service"
)

// 三個平台的瀏覽器授權差在哪裡:端點、要的權限、怎麼確認拿到的是唯讀、怎麼撤銷。
//
//	GitHub  GitHub App 的 user access token(不是 OAuth App:repo scope 可以寫入)。權限由 App 設定決定,
//	        授權時檢查可存取的安裝裡每一項權限都是 read,否則不收
//	GitLab  scope read_api(讀 /user 也包含在內)
//	Google  cloud-platform.read-only(和服務帳戶金鑰讀 Cloud Run、Logging、Monitoring 用的相同)+ openid email(顯示是誰授權的),offline
//
// 三個都用授權碼 + PKCE(S256),都要求會過期的 access token 與 refresh token。

const (
	githubAuthorizeURL = "https://github.com/login/oauth/authorize"
	githubTokenURL     = "https://github.com/login/oauth/access_token"
	githubUserPrefix   = "ghu_" // GitHub App 的 user access token
	maxInstallPages    = 10

	googleAuthorizeURL = "https://accounts.google.com/o/oauth2/v2/auth"
	googleRevokeURL    = "https://oauth2.googleapis.com/revoke"
	googleUserInfoURL  = "https://openidconnect.googleapis.com/v1/userinfo"

	gitlabScope = "read_api"
)

// oauthProvider 一個平台。base 是 GitLab 的網址(其他平台忽略)
type oauthProvider struct {
	kind, appKind, platform string
	// gitlab 用 GitLab 的對外設定(內網主機例外、自訂 CA),網址由組織決定
	gitlab bool

	authorizeURL func(base string) string
	tokenURL     func(base string) string
	authParams   url.Values
	// checkGrant 拿到的權杖是不是唯讀、是不是預期的種類
	checkGrant func(r tokenReply) error
	// identify 查授權的是哪個帳號(也確認權杖能用、權限沒超過)
	identify func(ctx context.Context, d egress.Doer, base, access string) (Identity, error)
	// recheck 換新之後確認權限沒變大(nil = 換新的回應本身帶 scope,checkGrant 就看得出來)
	recheck func(ctx context.Context, d egress.Doer, base, access string) error
	// revoke 撤銷這個授權
	revoke func(ctx context.Context, d egress.Doer, app oauthApp, t oauthToken) error
	// discard 丟掉剛拿到、不收的權杖(不能動到同一個人的其他授權)
	discard func(ctx context.Context, d egress.Doer, app oauthApp, t oauthToken) error
	// revokeNeedsApp 撤銷要用 client secret
	revokeNeedsApp bool
}

func fixed(u string) func(string) string { return func(string) string { return u } }

var oauthProviders = map[string]*oauthProvider{
	CredGitHub: {
		kind: CredGitHub, appKind: CredGitHubApp, platform: "GitHub",
		authorizeURL: fixed(githubAuthorizeURL), tokenURL: fixed(githubTokenURL),
		checkGrant: githubGrant, identify: githubIdentify, recheck: githubRecheck, revoke: githubRevoke("grant"), discard: githubRevoke("token"), revokeNeedsApp: true,
	},
	CredGitLab: {
		kind: CredGitLab, appKind: CredGitLabApp, platform: "GitLab", gitlab: true,
		authorizeURL: func(base string) string { return base + "/oauth/authorize" },
		tokenURL:     func(base string) string { return base + "/oauth/token" },
		authParams:   url.Values{"scope": {gitlabScope}},
		checkGrant:   gitlabGrant, identify: gitlabIdentify, revoke: gitlabRevoke, discard: gitlabRevoke, revokeNeedsApp: true,
	},
	CredGCP: {
		kind: CredGCP, appKind: CredGCPApp, platform: "Google",
		authorizeURL: fixed(googleAuthorizeURL), tokenURL: fixed(gcpTokenURL),
		// offline + consent:每次授權都拿得到 refresh token
		authParams: url.Values{"scope": {"openid email " + GCPReadOnlyScope}, "access_type": {"offline"}, "prompt": {"consent"}},
		checkGrant: googleGrant, identify: googleIdentify, revoke: googleRevoke,
		// Google 的撤銷是整個授權(同一個人、同一個 client 的全部權杖):不收的權杖直接丟掉,不撤銷,免得弄壞現有連線
		discard: nil,
	},
}

// ---- 權杖端點 ----

// tokenReply 權杖端點的回應
type tokenReply struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int    `json:"expires_in"`
	RefreshExpiresIn int    `json:"refresh_token_expires_in"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
}

// grantError 權杖端點拒絕。Code 限制成小寫英文與底線(不帶上游的其他文字)
type grantError struct{ Code string }

func (e *grantError) Error() string { return "token endpoint rejected the grant: " + e.Code }

// dead 授權本身失效了(更新權杖被撤銷、用過、過期):要重新授權。client secret 錯之類的不算
func (e *grantError) dead() bool { return e.Code == "invalid_grant" || e.Code == "bad_refresh_token" }

func tokenCall(ctx context.Context, d egress.Doer, endpoint string, form url.Values) (tokenReply, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenReply{}, service.Fail(502, "invalid token endpoint")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "omixor")
	r, err := egress.Fetch(d, req)
	if err != nil {
		return tokenReply{}, err
	}
	var out tokenReply
	parsed := json.Unmarshal(r.Body, &out) == nil
	switch { // GitHub 用 200 + error;其他用 400 / 401
	case parsed && out.Error != "", r.Status == http.StatusBadRequest, r.Status == http.StatusUnauthorized:
		return tokenReply{}, &grantError{Code: rejectCode(r.Body)}
	case !r.OK() || !parsed || out.AccessToken == "":
		return tokenReply{}, service.Fail(502, "the token endpoint returned an unexpected response (HTTP %d)", r.Status)
	}
	return out, nil
}

var errNotExpiring = service.Fail(409, "the platform did not return an expiring access token with a refresh token; enable expiring user tokens (GitHub App: Expire user authorization tokens) or offline access and try again")

// token 回應 → 要存的權杖;沒有 refresh token 或期限的不收
func (r tokenReply) token(now time.Time, prev oauthToken) (oauthToken, error) {
	t := prev
	t.Access, t.Expires = r.AccessToken, now.Add(time.Duration(r.ExpiresIn)*time.Second)
	if r.RefreshToken != "" { // Google 不換 refresh token:沿用
		t.Refresh, t.RefreshExpires = r.RefreshToken, time.Time{}
		if r.RefreshExpiresIn > 0 {
			t.RefreshExpires = now.Add(time.Duration(r.RefreshExpiresIn) * time.Second)
		}
	}
	if t.Access == "" || t.Refresh == "" || r.ExpiresIn <= 0 {
		return oauthToken{}, errNotExpiring
	}
	return t, nil
}

// ---- 權限檢查 ----

// errExcessAccess errTooMuch 的辨認用(errors.Is)
var errExcessAccess = errors.New("more than read-only access")

// excessAccess 對外是裡面那個 409,同時認得出是「權限超過唯讀」
type excessAccess struct{ err error }

func (e excessAccess) Error() string        { return e.err.Error() }
func (e excessAccess) Unwrap() error        { return e.err }
func (e excessAccess) Is(target error) bool { return target == errExcessAccess }

func errTooMuch(platform string) error {
	return excessAccess{service.Fail(409, "%s granted more than read-only access; nothing was saved. Limit the application to read permissions and try again", platform)}
}

func scopesWithin(scope string, required string, allowed ...string) bool {
	got := strings.Fields(strings.ReplaceAll(scope, ",", " "))
	for _, s := range got {
		if s != required && !slices.Contains(allowed, s) {
			return false
		}
	}
	return slices.Contains(got, required)
}

func githubGrant(r tokenReply) error {
	if !strings.HasPrefix(r.AccessToken, githubUserPrefix) || strings.TrimSpace(r.Scope) != "" {
		return service.Fail(409, "GitHub did not return a GitHub App user token; register a GitHub App (not an OAuth App)")
	}
	return nil
}

func gitlabGrant(r tokenReply) error {
	if !scopesWithin(r.Scope, gitlabScope, "read_user") {
		return errTooMuch("GitLab")
	}
	return nil
}

func googleGrant(r tokenReply) error {
	if !slices.Contains(strings.Fields(r.Scope), GCPReadOnlyScope) {
		return service.Fail(409, "the Google Cloud read-only permission was not granted; start again and allow it on the consent screen")
	}
	if !scopesWithin(r.Scope, GCPReadOnlyScope, "openid", "email", "https://www.googleapis.com/auth/userinfo.email") {
		return errTooMuch("Google")
	}
	return nil
}

// ---- 帳號 ----

// getJSON 用 access token GET 一個固定的 API
func getJSON(ctx context.Context, d egress.Doer, platform, endpoint, access string, out any) error {
	r, err := get(ctx, d, endpoint, map[string]string{"Authorization": "Bearer " + access, "Accept": "application/json", "User-Agent": "omixor"})
	if err != nil {
		return err
	}
	if !r.OK() {
		return rejectedBy(platform, r)
	}
	if json.Unmarshal(r.Body, out) != nil {
		return service.Fail(502, "%s returned an unexpected response while verifying the credential", platform)
	}
	return nil
}

func unexpected(platform string) error {
	return service.Fail(502, "%s returned an unexpected response while verifying the credential", platform)
}

// githubIdentify 帳號,以及可存取的安裝裡的權限全部要是 read(App 沒安裝就無從確認,也讀不到私有 repo:不收)
func githubIdentify(ctx context.Context, d egress.Doer, _, access string) (Identity, error) {
	var u struct {
		Login string `json:"login"`
	}
	if err := getJSON(ctx, d, "GitHub", githubAPIBase+"/user", access, &u); err != nil {
		return Identity{}, err
	}
	if u.Login == "" {
		return Identity{}, unexpected("GitHub")
	}
	for page := 1; page <= maxInstallPages; page++ {
		var in struct {
			Installations []struct {
				Permissions map[string]string `json:"permissions"`
			} `json:"installations"`
		}
		if err := getJSON(ctx, d, "GitHub", githubAPIBase+"/user/installations?per_page=100&page="+strconv.Itoa(page), access, &in); err != nil {
			return Identity{}, err
		}
		if page == 1 && len(in.Installations) == 0 {
			return Identity{}, service.Fail(409, "this GitHub App is not installed on any repository this account can access; install the app first, then authorize again")
		}
		for _, i := range in.Installations {
			for _, level := range i.Permissions {
				if level != "read" {
					return Identity{}, errTooMuch("GitHub")
				}
			}
		}
		if len(in.Installations) < 100 {
			return Identity{Account: u.Login, Scopes: []string{"GitHub App (read-only)"}}, nil
		}
	}
	return Identity{}, service.Fail(409, "this GitHub App has too many installations to check; use an app dedicated to your organization")
}

// githubRecheck 換新之後再查一次安裝的權限(和授權時同一套檢查)
func githubRecheck(ctx context.Context, d egress.Doer, base, access string) error {
	_, err := githubIdentify(ctx, d, base, access)
	return err
}

func gitlabIdentify(ctx context.Context, d egress.Doer, base, access string) (Identity, error) {
	var u struct {
		Username string `json:"username"`
	}
	if err := getJSON(ctx, d, "GitLab", base+"/api/v4/user", access, &u); err != nil {
		return Identity{}, err
	}
	if u.Username == "" {
		return Identity{}, unexpected("GitLab")
	}
	return Identity{Account: u.Username, Scopes: []string{gitlabScope}}, nil
}

func googleIdentify(ctx context.Context, d egress.Doer, _, access string) (Identity, error) {
	var u struct {
		Email string `json:"email"`
	}
	if err := getJSON(ctx, d, "Google", googleUserInfoURL, access, &u); err != nil {
		return Identity{}, err
	}
	if u.Email == "" {
		return Identity{}, unexpected("Google")
	}
	return Identity{Account: u.Email, Scopes: []string{GCPReadOnlyScope}}, nil
}

// ---- 撤銷 ----

func send(ctx context.Context, d egress.Doer, req *http.Request) error {
	req.Header.Set("User-Agent", "omixor")
	r, err := egress.Fetch(d, req)
	if err != nil {
		return err
	}
	if !r.OK() {
		return fmt.Errorf("revoke: HTTP %d", r.Status)
	}
	return nil
}

func postForm(ctx context.Context, d egress.Doer, endpoint string, form url.Values) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return errors.New("revoke: invalid endpoint")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return send(ctx, d, req)
}

// githubRevoke DELETE /applications/{client_id}/grant(整個授權)或 /token(只有這一個權杖);用 client id 與 secret 認證
func githubRevoke(what string) func(context.Context, egress.Doer, oauthApp, oauthToken) error {
	return func(ctx context.Context, d egress.Doer, app oauthApp, t oauthToken) error {
		body, _ := json.Marshal(map[string]string{"access_token": t.Access})
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, githubAPIBase+"/applications/"+url.PathEscape(app.ClientID)+"/"+what, strings.NewReader(string(body)))
		if err != nil {
			return errors.New("revoke: invalid endpoint")
		}
		req.SetBasicAuth(app.ClientID, app.ClientSecret)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("Content-Type", "application/json")
		return send(ctx, d, req)
	}
}

func gitlabRevoke(ctx context.Context, d egress.Doer, app oauthApp, t oauthToken) error {
	var first error
	for _, tok := range []string{t.Refresh, t.Access} {
		err := postForm(ctx, d, t.BaseURL+"/oauth/revoke", url.Values{"token": {tok}, "client_id": {app.ClientID}, "client_secret": {app.ClientSecret}})
		if first == nil {
			first = err
		}
	}
	return first
}

func googleRevoke(ctx context.Context, d egress.Doer, _ oauthApp, t oauthToken) error {
	return postForm(ctx, d, googleRevokeURL, url.Values{"token": {t.Refresh}})
}

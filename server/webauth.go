package server

// webauth.go 瀏覽器畫面(webui.go)的登入與 cookie 認證;只在畫面啟用時掛上。
//
//	GET  /api/auth/web/status             {mode: "server", loggedIn, user?, methods, capabilities, denied?, unavailable?}(不用登入)
//	GET  /api/auth/web/evoleap/start      導去 evoleap 核准頁(設一次性綁定 cookie)
//	GET  /api/auth/web/evoleap/callback   核准後回來:發 web session(HttpOnly cookie),導回 /console/;失敗導回 /console/?login_error=<代碼>
//	POST /api/auth/web/login              LDAP 帳號密碼登入,發同一種 web session(webauth_ldap.go;要 CSRF 標頭與同源)
//	POST /api/auth/web/logout             撤銷 session、清 cookie(要 X-Omixor-CSRF: 1 與同源)
//	GET  /api/web/orgs/{org}/attachments/{id}   附件原始圖片(<img> 用;只收 cookie,權限同核心的附件)
//
// cookie 認證(core/api 的 Session)的限制,比使用者自己的 omx_ token 窄(畫面一旦有 XSS 時的上限):
//   - 只開放白名單的路由(預設拒絕;白名單 = 核心內建的 builtinWebRoutes + 各模組在 Module.Web 宣告的路由,建立 handler 時才組,見 webroutes.go):不能產生配對碼(換長期 token)、刪除組織(核心限伺服器管理員);/api/admin/* 與系統層只開下面列的那幾條
//   - 組織的外觀(PUT /api/orgs/{org}:名稱、圖示、顏色、備註)開放給該組織的管理員(核心判斷);建立組織(POST /api/orgs)不降級:
//     瀏覽器裡的伺服器管理員保留真正的角色(核心判斷),每個使用者每分鐘有上限(webthrottle.go);建立者由核心加成管理員成員(Principal.Browser)。刪除一律不開
//   - 組織成員(新增、改角色、移除)與組織層的功能開關開放給瀏覽器的組織管理員(核心判斷,成員 403);同樣要 CSRF 標頭與同源
//   - 模組的網頁介面由模組自己宣告(core/module/web.go:路由、種類 WebRead/WebWrite/WebCredentialWrite/WebPublish、畫面的區段與分頁);沒編進來的模組,路由是 403、畫面能力清單也沒有。
//     宣告的路由要在 /api/orgs/{org}/ 底下、不含 admin、claim、worker、token、pair(註冊時檢查);限頻群組(Throttle)必填於 WebCredentialWrite 與 WebPublish;
//     WebPublish 另外要求 body 帶 confirm: true(400)並寫稽核 web.publish(withAudit)
//   - 組織整合憑證(GitHub、GitLab、GCP)的設定、刪除、重新驗證開放給瀏覽器的組織管理員(核心判斷):write-only(token 送出後沒有任何路由讀得回來),
//     先向平台驗證才存,回應只有狀態(沒有 token),要 CSRF 標頭與同源,每個使用者每分鐘有上限(webthrottle.go);稽核在核心
//   - 伺服器管理員在瀏覽器裡當一般成員:只看得到自己是成員的組織,沒有跨組織權限。例外只有建立組織和 serverAdminPatterns
//     (稽核紀錄、使用者清單、停用/啟用、撤銷 OAuth 授權、系統層功能開關、登入方式的狀態與 LDAP 連線測試、LDAP 登入設定):後者只放行伺服器管理員,寫入限頻
//   - 子項領取的回應拿掉角色憑證
//   - web session 的 token 當 Bearer 用一律拒絕,畫面沒啟用時也一樣(core/api 的 RejectWebBearer;MCP 端點本來就拒收)
//   - https 時兩個 cookie 都加 __Host- 前綴(Path=/、Secure、不帶 Domain,子網域塞不進來);本機 http 開發沒有前綴
// 組織隔離與受限專案由核心 service 層判斷,這裡不另外過濾。

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"omixor-core/cookie"
	"slices"
	"strings"
	"time"

	"omixor-core/api"
	"omixor-core/httperr"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

const (
	webSessionCookie = "omx_session"
	webLoginCookie   = "omx_web_login"
	webSessionTTL    = 12 * time.Hour
	webLoginTTL      = 10 * time.Minute
)

var errWebRoute = &service.Error{Code: 403, Msg: "網頁版的登入不能做這個操作"}
var errWebThrottled = &service.Error{Code: 429, Msg: "操作太頻繁,請稍後再試"}
var errWebConfirm = &service.Error{Code: 400, Msg: "對外發布要在內容帶 confirm: true"}
var errWebAudit = &service.Error{Code: 503, Msg: "暫時無法發布(稽核不可用)"}

// browserPrincipal 瀏覽器裡的身分:伺服器管理員也當一般成員
func browserPrincipal(p *model.Principal) *model.Principal {
	q := *p
	q.User.Role = "member"
	q.Browser = true
	return &q
}

// admitBrowser 瀏覽器 session 這個路由用的身分:建立組織與 serverAdminPatterns 保留真正的角色,其餘降級;
// serverAdminPatterns 不是伺服器管理員直接拒絕
func admitBrowser(pattern string, p *model.Principal) (*model.Principal, error) {
	adminOnly := slices.Contains(serverAdminPatterns, pattern)
	if adminOnly && !p.ServerAdmin() {
		return nil, errWebRoute
	}
	if !adminOnly && pattern != orgCreatePattern {
		return browserPrincipal(p), nil
	}
	q := *p
	q.Browser = true
	return &q, nil
}

// sessionConfig coreSession 的選項(沒給的功能就沒有)
type sessionConfig struct {
	audit    func(p *model.Principal, action, org string, detail map[string]any)
	orgAdmin func(p *model.Principal, org string) error
}

type sessionOption func(*sessionConfig)

// withAudit 設定稽核寫入(通常是 svc.Audit):WebPublish 的路由放行時記一筆。
// 沒設的話 WebPublish 的路由一律拒絕(寫不了稽核就不能放行對外發布)
func withAudit(f func(p *model.Principal, action, org string, detail map[string]any)) sessionOption {
	return func(c *sessionConfig) { c.audit = f }
}

// withOrgAdmin 設定「是不是組織管理員」(通常是 svc.RequireOrgAdmin):限頻的合計名額只算做得了那件事的人。
// 沒設的話每個請求都算
func withOrgAdmin(f func(p *model.Principal, org string) error) sessionOption {
	return func(c *sessionConfig) { c.orgAdmin = f }
}

// mayUseSharedBudget 限頻路由做得了的人:組織路由要是組織管理員,其他(建立組織、伺服器管理)要是伺服器管理員。
// 真正的權限仍由核心判斷;這裡只決定要不要佔大家共用的名額
func (c sessionConfig) mayUseSharedBudget(p *model.Principal, org string) bool {
	switch {
	case c.orgAdmin == nil:
		return true
	case org == "":
		return p.ServerAdmin()
	}
	return c.orgAdmin(p, org) == nil
}

// coreSession core/api 的 cookie 認證設定(規則見檔頭)。路由白名單在這裡(建立 handler 時)才組:模組在 init() 註冊,package 初始化時還不齊
func coreSession(cookieName string, throttle *writeThrottle, opts ...sessionOption) *api.Session {
	var cfg sessionConfig
	for _, o := range opts {
		o(&cfg)
	}
	routes := newWebRouteSet()
	return &api.Session{
		Cookie: cookieName,
		Admit: func(r *http.Request, p *model.Principal, cookie bool) (*model.Principal, error) {
			if !cookie {
				return p, nil
			}
			route, ok := routes[r.Pattern]
			if !ok {
				return nil, errWebRoute
			}
			if route.Kind == module.WebPublish { // 對外發布:body 要明確帶 confirm: true,放行時記稽核
				if err := requireConfirm(r); err != nil {
					return nil, err
				}
			}
			q, err := admitBrowser(r.Pattern, p)
			if err != nil { // 先擋身分再計數:不能做的人不佔限頻名額
				return nil, err
			}
			if route.Throttle != "" && !throttle.allow(route.Throttle, p.User.ID, cfg.mayUseSharedBudget(q, r.PathValue("org"))) {
				return nil, errWebThrottled
			}
			if route.Kind == module.WebPublish {
				if cfg.audit == nil {
					return nil, errWebAudit
				}
				cfg.audit(q, "web.publish", r.PathValue("org"), map[string]any{"route": r.Pattern})
			}
			return q, nil
		},
	}
}

// maxConfirmBody 讀 confirm 時最多讀的 body;超過就拒絕(發布的 body 不該這麼大)
const maxConfirmBody = 1 << 20

// requireConfirm body 是 JSON 物件且 confirm 為 true,否則 400;讀完把 body 還原,後面的處理照常讀得到
func requireConfirm(r *http.Request) error {
	buf, err := io.ReadAll(io.LimitReader(r.Body, maxConfirmBody+1))
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(buf))
	if err != nil || len(buf) > maxConfirmBody {
		return &service.Error{Code: 400, Msg: "請求內容無法讀取或太大"}
	}
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if json.Unmarshal(buf, &in) != nil || !in.Confirm {
		return errWebConfirm
	}
	return nil
}

// guardCookieResponses 包住核心 API:cookie 認證的回應不快取;子項領取的回應拿掉角色憑證
func guardCookieResponses(cookieName string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(cookieName); err != nil || r.Header.Get("Authorization") != "" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodPost || !strings.Contains(r.URL.Path, "/items/") || !strings.HasSuffix(r.URL.Path, "/claim") {
			next.ServeHTTP(w, r)
			return
		}
		buf := &bufferedResponse{header: w.Header(), code: http.StatusOK}
		next.ServeHTTP(buf, r)
		body := buf.body.Bytes()
		if buf.code < 300 {
			var out struct {
				Result map[string]json.RawMessage `json:"result"`
			}
			if err := json.Unmarshal(body, &out); err != nil || out.Result == nil { // 讀不懂就整份不給(不能漏出憑證)
				writeWebJSON(w, 500, map[string]any{"error": "伺服器錯誤"})
				return
			}
			delete(out.Result, "credential")
			body, _ = json.Marshal(out)
		}
		w.Header().Del("Content-Length")
		w.WriteHeader(buf.code)
		_, _ = w.Write(body)
	})
}

type bufferedResponse struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (b *bufferedResponse) Header() http.Header         { return b.header }
func (b *bufferedResponse) WriteHeader(code int)        { b.code = code }
func (b *bufferedResponse) Write(p []byte) (int, error) { return b.body.Write(p) }

func writeWebJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// cookie https 時用 __Host- 前綴(規定要 Secure、Path=/、不帶 Domain);http(本機開發)瀏覽器不收這種前綴,用原名與窄路徑
func (u *webUI) cookie(name, value, path string, maxAge int, same http.SameSite) *http.Cookie {
	return cookie.New(name, value, path, maxAge, cookie.Opts{SameSite: same, Secure: u.https(), HostPrefix: u.https()})
}

func (u *webUI) cookieName(name string) string {
	if u.https() {
		return "__Host-" + name
	}
	return name
}

func (u *webUI) sessionName() string { return u.cookieName(webSessionCookie) }

func (u *webUI) sessionCookie(value string, maxAge int) *http.Cookie {
	return u.cookie(webSessionCookie, value, "/api", maxAge, http.SameSiteStrictMode)
}

// loginCookie 要 Lax:evoleap 核准後導回來是跨站的頂層 GET
func (u *webUI) loginCookie(value string, maxAge int) *http.Cookie {
	return u.cookie(webLoginCookie, value, "/api/auth/web", maxAge, http.SameSiteLaxMode)
}

func cookieValue(r *http.Request, name string) string {
	if c, err := r.Cookie(name); err == nil {
		return c.Value
	}
	return ""
}

func loginErrorCode(err error) string {
	var se *service.Error
	if errors.As(err, &se) {
		switch se.Code {
		case 403:
			return "denied"
		case 429:
			return "throttled"
		case 400:
			return "expired"
		}
	}
	return "unavailable"
}

func (u *webUI) mountAuth(mux *http.ServeMux, svc *service.Service) {
	callback := u.public + "/api/auth/web/evoleap/callback"
	caps, adminCaps := webCapabilities(false), webCapabilities(true) // 建立 handler 時組(模組已註冊)
	fail := func(w http.ResponseWriter, r *http.Request, err error) {
		httperr.Report("web evoleap 登入", err) // 內部細節只進 log;畫面只拿到固定代碼
		http.Redirect(w, r, uiPrefix+"?login_error="+loginErrorCode(err), http.StatusSeeOther)
	}
	mux.HandleFunc("GET /api/auth/web/status", func(w http.ResponseWriter, r *http.Request) {
		methods := []string{}
		if svc.OAuthEvoleapEnabled() {
			methods = append(methods, "evoleap")
		}
		if svc.LDAPSettings().Dir != nil {
			methods = append(methods, "ldap")
		}
		out := map[string]any{"mode": "server", "loggedIn": false, "methods": methods, "capabilities": caps}
		if tok := cookieValue(r, u.sessionName()); tok != "" {
			p, err := svc.WebSession(tok)
			var se *service.Error
			switch {
			case err == nil:
				out["loggedIn"] = true
				if p.ServerAdmin() {
					out["capabilities"] = adminCaps
				}
				out["user"] = map[string]any{"id": p.User.ID, "name": p.User.Name, "email": p.User.Email, "admin": false,
					// 只用來決定畫面要不要顯示「新增組織」;實際權限在核心(建立組織時判斷),畫面其他地方都當一般成員(管理員專用頁看 capabilities)
					"serverAdmin": p.ServerAdmin()}
			case errors.As(err, &se) && se.Code < 500: // 無效、過期、撤銷、停用:清掉 cookie(503 = 暫時確認不了,cookie 留著)
				http.SetCookie(w, u.sessionCookie("", -1))
				if p != nil {
					out["denied"] = se.Msg
				}
			default:
				httperr.LogMasked("GET /api/auth/web/status", err)
				out["unavailable"] = "暫時無法確認登入狀態,請稍後再試"
			}
		}
		writeWebJSON(w, 200, out)
	})
	u.mountLDAPLogin(mux, svc) // POST /api/auth/web/login(webauth_ldap.go)
	mux.HandleFunc("GET /api/auth/web/evoleap/start", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		loginURL, binding, err := svc.StartWebEvoleapLogin(callback, service.ClientIP(r))
		if err != nil {
			fail(w, r, err)
			return
		}
		http.SetCookie(w, u.loginCookie(binding, int(webLoginTTL.Seconds())))
		http.Redirect(w, r, loginURL, http.StatusSeeOther)
	})
	mux.HandleFunc("GET /api/auth/web/evoleap/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q := r.URL.Query()
		binding := cookieValue(r, u.cookieName(webLoginCookie))
		res, used, err := svc.CompleteWebEvoleapLogin(q.Get("id"), q.Get("code"), binding, service.ClientIP(r), webSessionTTL)
		if used { // 是這次登入的回呼:綁定值只用一次(對不上的請求不能弄壞進行中的登入)
			http.SetCookie(w, u.loginCookie("", -1))
		}
		if err != nil {
			fail(w, r, err)
			return
		}
		http.SetCookie(w, u.sessionCookie(res.Token, int(webSessionTTL.Seconds())))
		http.Redirect(w, r, uiPrefix, http.StatusSeeOther)
	})
	mux.HandleFunc("POST /api/auth/web/logout", func(w http.ResponseWriter, r *http.Request) {
		if !api.SameOriginWrite(r) {
			writeWebJSON(w, 403, map[string]any{"error": "跨站請求檢查沒過"})
			return
		}
		if tok := cookieValue(r, u.sessionName()); tok != "" {
			if err := svc.EndWebSession(tok); err != nil {
				var se *service.Error
				if !errors.As(err, &se) { // 撤銷沒成功:cookie 留著,讓使用者可以再按一次
					httperr.LogMasked("POST /api/auth/web/logout", err)
					writeWebJSON(w, 503, map[string]any{"error": "暫時無法登出,請稍後再試"})
					return
				}
			}
		}
		http.SetCookie(w, u.sessionCookie("", -1))
		writeWebJSON(w, 200, map[string]any{"result": true})
	})
	mux.HandleFunc("GET /api/web/orgs/{org}/attachments/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, err := svc.WebSession(cookieValue(r, u.sessionName()))
		var data []byte
		var mime string
		if err == nil {
			data, mime, err = svc.GetAttachment(browserPrincipal(p), r.PathValue("org"), r.PathValue("id"))
		}
		if err != nil {
			in := httperr.Report("GET 附件圖片", err)
			writeWebJSON(w, in.StatusOr(500), in.Body())
			return
		}
		h := w.Header()
		h.Set("Content-Type", mime)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "private, no-store")
		_, _ = w.Write(data)
	})
}

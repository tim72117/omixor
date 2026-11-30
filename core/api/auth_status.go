package api

// auth_status.go 登入方式的唯讀狀態與 LDAP 連線測試(伺服器管理員;規則在 service/auth_status.go)
//
//	GET  /api/admin/auth        → {evoleap: {server}|null, ldap: {…}|null, gitlab: {server}|null}(不含任何密碼、金鑰)
//	POST /api/admin/auth/test   → {ok, message}(不收任何輸入,只測目前生效的 LDAP)
//	GET  /api/admin/auth/ldap       LDAP 設定(只收瀏覽器登入的伺服器管理員;不含密碼;ldap_settings.go)
//	POST /api/admin/auth/ldap       {config, bindPassword?, testUsername, testPassword, currentPassword?, currentUsername?} 儲存並套用;config.enabled = false 停用。
//	                                先重新確認操作者本人(service/reauth.go;失敗不回 401)
//	POST /api/admin/auth/ldap/test  同樣的內容,只測試登入、不存

import (
	"encoding/json"
	"net/http"
	"strconv"

	"omixor-core/model"
	"omixor-core/service"
)

func (a *API) authStatusRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/auth", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		st, err := a.Svc.AuthStatus(p)
		reply(w, st, err)
	}))
	mux.HandleFunc("POST /api/admin/auth/test", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		res, err := a.Svc.TestLDAPConnection(p)
		reply(w, res, err)
	}))
	a.ldapSettingsRoutes(mux)
}

// ldapSettingsRoutes 網頁設定 LDAP(只收瀏覽器 session 的伺服器管理員,service 判斷)
func (a *API) ldapSettingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/auth/ldap", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		res, err := a.Svc.LDAPAdminSettings(p)
		reply(w, res, err)
	}))
	mux.HandleFunc("POST /api/admin/auth/ldap", a.authed(ldapSettingsHandler(a.Svc.SaveLDAPSettings)))
	mux.HandleFunc("POST /api/admin/auth/ldap/test", a.authed(ldapSettingsHandler(a.Svc.TestLDAPSettings)))
}

// maxLDAPSettingsBody 設定加 CA 憑證不會超過
const maxLDAPSettingsBody = 128 << 10

// ldapSettingsHandler 讀設定輸入、交給 service;解析失敗只回固定句子(內容有密碼)
func ldapSettingsHandler[T any](f func(*model.Principal, service.LDAPSettingsInput, string) (T, error)) handler {
	return func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in service.LDAPSettingsInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLDAPSettingsBody)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]any{"error": "請求內容無法讀取或太大"})
			return
		}
		res, err := f(p, in, service.ClientIP(r))
		if e, ok := err.(*service.Error); ok && e.Code == 429 {
			if sec, ok := e.Data["retryAfter"].(int); ok && sec > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(sec))
			}
		}
		reply(w, res, err)
	}
}

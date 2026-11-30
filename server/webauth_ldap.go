package server

// webauth_ldap.go 瀏覽器畫面的 LDAP 帳號密碼登入(身分規則與限額見 core/service/web_ldap.go)。
//
//	POST /api/auth/web/login {username, password} → {result: true},設 session cookie(和 evoleap 網頁登入同一種);回應不含 token
//
// 要 X-Omixor-CSRF: 1 與同源(防登入 CSRF:別的網站不能讓瀏覽器登入成他指定的帳號)。
// 錯誤:帳密錯 401、停用或不能建立帳號 403、沒啟用 LDAP 404、鎖定與太頻繁 429(帶 Retry-After)、目錄故障 502。密碼不寫進任何紀錄

import (
	"encoding/json"
	"net/http"
	"strconv"

	"omixor-core/api"
	"omixor-core/httperr"
	"omixor-core/service"
)

// maxLoginBody 帳號密碼的請求不會大
const maxLoginBody = 4 << 10

func (u *webUI) mountLDAPLogin(mux *http.ServeMux, svc *service.Service) {
	mux.HandleFunc("POST /api/auth/web/login", func(w http.ResponseWriter, r *http.Request) {
		if !api.SameOriginWrite(r) {
			writeWebJSON(w, 403, map[string]any{"error": "跨站請求檢查沒過"})
			return
		}
		var in struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLoginBody)).Decode(&in); err != nil {
			writeWebJSON(w, 400, map[string]any{"error": "請求內容無法讀取或太大"})
			return
		}
		res, err := svc.LoginWebWithLDAP(in.Username, in.Password, service.ClientIP(r), webSessionTTL)
		if err != nil {
			info := httperr.Report("web LDAP 登入", err)
			if sec, ok := info.Data["retryAfter"].(int); ok && sec > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(sec))
			}
			writeWebJSON(w, info.StatusOr(500), map[string]any{"error": info.Msg})
			return
		}
		http.SetCookie(w, u.sessionCookie(res.Token, int(webSessionTTL.Seconds())))
		writeWebJSON(w, 200, map[string]any{"result": true})
	})
}

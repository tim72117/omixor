package service

// auth_status.go 伺服器管理員看「這台伺服器開了哪些登入方式」與 LDAP 連線測試。唯讀;LDAP 設定的修改在 ldap_settings*.go。
// 回應不含任何密碼、金鑰、token、服務帳號 DN;連線測試不收任何輸入(只測啟動時設定的那一台),結果是固定句子,原文只進 log

import (
	"errors"
	"log"
	"net/url"

	"omixor-core/ldapauth"
	"omixor-core/model"
)

// directoryInspector 目錄可以選擇性地實作(ldapauth.Authenticator 有)
type directoryInspector interface {
	Describe() ldapauth.Description
	Check() error
}

// AuthStatus 各登入方式;nil = 沒有啟用
type AuthStatus struct {
	Evoleap *AuthProvider   `json:"evoleap"`
	LDAP    *LDAPAuthStatus `json:"ldap"`
	GitLab  *AuthProvider   `json:"gitlab"`
}

// AuthProvider 外部登入服務
type AuthProvider struct {
	// Server 協定與主機
	Server string `json:"server"`
}

// LDAPAuthStatus 目錄登入
type LDAPAuthStatus struct {
	ldapauth.Description
	// Admins 是伺服器管理員的帳號名單
	Admins      []string `json:"admins"`
	EmailDomain string   `json:"emailDomain"`
	TrustMail   bool     `json:"trustMail"`
	// Recheck 登入之後能不能向目錄重新確認帳號(要有服務帳號)
	Recheck bool `json:"recheck"`
}

// AuthCheck 連線測試的結果
type AuthCheck struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func originOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return ""
}

// AuthStatus 登入方式的唯讀狀態(伺服器管理員)
func (s *Service) AuthStatus(p *model.Principal) (*AuthStatus, error) {
	if err := needServerAdmin(p); err != nil {
		return nil, err
	}
	out := &AuthStatus{}
	if s.OAuthEvoleapEnabled() {
		out.Evoleap = &AuthProvider{Server: originOf(s.Evoleap)}
	}
	if set := s.LDAPSettings(); set.Dir != nil {
		st := &LDAPAuthStatus{Admins: append([]string{}, set.Admins...), EmailDomain: set.EmailDomain, TrustMail: set.TrustMail}
		if d, ok := set.Dir.(directoryInspector); ok {
			st.Description = d.Describe()
		}
		_, st.Recheck = rechecker(set)
		out.LDAP = st
	}
	if s.GitLabEnabled() {
		out.GitLab = &AuthProvider{Server: originOf(s.GitLabOrigin())}
	}
	return out, nil
}

// ldapCheckFailed 連線測試各階段給管理員看的固定句子
var ldapCheckFailed = map[string]string{
	ldapauth.StageCACert:      "讀不到或無法使用 CA 憑證檔(OMIXOR_LDAP_CA_CERT)",
	ldapauth.StageDial:        "連不到 LDAP 伺服器(位址、防火牆或 TLS 憑證)",
	ldapauth.StageStartTLS:    "StartTLS 失敗",
	ldapauth.StageServiceBind: "服務帳號 bind 失敗(檢查 DN 與密碼)",
	ldapauth.StageSearch:      "讀不到搜尋起點(檢查 OMIXOR_LDAP_BASE_DN 與服務帳號權限)",
}

// TestLDAPConnection 用目前生效的設定測一次連線(伺服器管理員);測不過不是錯誤,在 AuthCheck 裡
func (s *Service) TestLDAPConnection(p *model.Principal) (*AuthCheck, error) {
	if err := needServerAdmin(p); err != nil {
		return nil, err
	}
	d, ok := s.LDAPSettings().Dir.(directoryInspector)
	if !ok {
		return nil, fail(404, "這台伺服器沒有啟用 LDAP 登入")
	}
	out := &AuthCheck{OK: true, Message: "連線成功"}
	if !d.Describe().ServiceAccount {
		out.Message = "連線成功(沒有服務帳號,只測到連線)"
	}
	if err := d.Check(); err != nil {
		log.Printf("LDAP 連線測試失敗:%v", err)
		out = &AuthCheck{Message: "連線失敗,詳細原因見伺服器紀錄"}
		var se *ldapauth.StageError
		if errors.As(err, &se) {
			messages := ldapCheckFailed
			if s.ldapManage.web && s.ldapManage.env == nil { // 網頁設定的:不提環境變數
				messages = ldapSettingsCheckFailed
			}
			if messages[se.Stage] != "" {
				out.Message = messages[se.Stage]
			}
		}
	}
	s.Audit(p, "auth.ldap.test", "", map[string]any{"ok": out.OK})
	return out, nil
}

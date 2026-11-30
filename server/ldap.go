package server

import (
	"fmt"
	"log"
	"net/url"
	"strings"

	"omixor-core/config"
	"omixor-core/ldapauth"
	"omixor-core/model"
	"omixor-core/service"
)

// configureLDAP 啟動時開 LDAP 登入。OMIXOR_LDAP_URL 有設 = 環境變數優先(網頁唯讀),
// 設了但不完整就回傳錯誤,讓伺服器啟動失敗,不要等到有人登入才發現。
// 沒設 = 用網頁存的設定(service/ldap_settings.go;存的有問題只記 log,不擋啟動),要在 configureSecrets 之後
func configureLDAP(svc *service.Service, getenv func(string) string) error {
	cfg, err := ldapauth.FromEnv(getenv)
	if err != nil {
		return err
	}
	if cfg == nil {
		svc.LoadStoredLDAP(log.Printf)
		return nil
	}
	a, err := ldapauth.New(*cfg)
	if err != nil {
		return err
	}
	svc.LDAP = a
	for _, v := range strings.Split(getenv("OMIXOR_LDAP_ADMINS"), ",") {
		if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
			svc.LDAPAdmins = append(svc.LDAPAdmins, v)
		}
	}
	domain := strings.TrimPrefix(strings.TrimSpace(getenv("OMIXOR_LDAP_EMAIL_DOMAIN")), "@")
	if strings.ContainsAny(domain, " @/") {
		return fmt.Errorf("OMIXOR_LDAP_EMAIL_DOMAIN 只要網域,例如 corp.example.com(收到 %q)", domain)
	}
	svc.LDAPEmailDomain = domain
	switch strings.ToLower(strings.TrimSpace(getenv("OMIXOR_LDAP_TRUST_MAIL"))) {
	case "1", "true", "yes", "on":
		svc.LDAPTrustMail = true
	}
	svc.UseEnvLDAP(envLDAPView(svc, *cfg, getenv))
	mode := "服務帳號搜尋"
	if cfg.BindDN == "" {
		mode = "直接用使用者身分 bind"
	}
	log.Printf("LDAP 登入已啟用:%s(%s),管理員 %d 人,預先加入的 email %s", cfg.URL, mode, len(svc.LDAPAdmins),
		map[bool]string{true: "會自動對上(OMIXOR_LDAP_TRUST_MAIL)", false: "不自動對上"}[svc.LDAPTrustMail])
	if u, err := url.Parse(cfg.URL); err == nil && u.Scheme == "ldap" && !cfg.StartTLS {
		log.Printf("警告:LDAP 用明文連線(ldap:// 且沒開 OMIXOR_LDAP_START_TLS),使用者密碼會在網路上明碼傳送;建議改 ldaps:// 或開 StartTLS")
	}
	if cfg.InsecureSkipVerify {
		log.Printf("警告:OMIXOR_LDAP_INSECURE_SKIP_VERIFY 開著,不驗證 LDAP 伺服器的憑證")
	}
	return nil
}

// ldapEnvVars 決定 LDAP 登入的環境變數(畫面列出有設哪些)
var ldapEnvVars = []*config.Var{
	config.LDAPURL, config.LDAPStartTLS, config.LDAPCACert, config.LDAPInsecureSkipVerify, config.LDAPBindDN,
	config.LDAPBindPassword, config.LDAPBindPasswordFile, config.LDAPBaseDN, config.LDAPUserFilter, config.LDAPUserDNTemplate,
	config.LDAPIDAttr, config.LDAPNameAttr, config.LDAPMailAttr, config.LDAPTimeoutSeconds, config.LDAPAdmins,
	config.LDAPEmailDomain, config.LDAPTrustMail,
}

// envLDAPView 給網頁唯讀顯示的環境變數設定:不含密碼與伺服器上的檔案路徑
func envLDAPView(svc *service.Service, c ldapauth.Config, getenv func(string) string) service.EnvLDAP {
	out := service.EnvLDAP{Vars: []string{}, Config: model.LDAPConfig{
		Enabled: true, URL: c.URL, StartTLS: c.StartTLS, InsecureSkipVerify: c.InsecureSkipVerify, BindDN: c.BindDN, BaseDN: c.BaseDN,
		UserFilter: c.UserFilter, UserDNTemplate: c.UserDNTemplate, IDAttr: c.IDAttr, NameAttr: c.NameAttr, MailAttr: c.MailAttr,
		Admins: svc.LDAPAdmins, EmailDomain: svc.LDAPEmailDomain, TrustMail: svc.LDAPTrustMail,
	}}
	if u, err := url.Parse(c.URL); err == nil && u.User != nil {
		u.User = nil
		out.Config.URL = u.String()
	}
	for _, v := range ldapEnvVars {
		if strings.TrimSpace(getenv(v.Name)) != "" {
			out.Vars = append(out.Vars, v.Name)
		}
	}
	return out
}

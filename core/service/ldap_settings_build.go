package service

// ldap_settings_build.go 網頁設定的 LDAP:整理、檢查、建立目錄(規則見 ldap_settings.go)

import (
	"crypto/x509"
	"encoding/pem"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"omixor-core/ldapauth"
	"omixor-core/model"
)

const (
	// maxLDAPField、maxLDAPCACert 網頁設定各欄位的長度上限
	maxLDAPField  = 1024
	maxLDAPCACert = 64 << 10
	// maxLDAPAdmins 管理員名單上限
	maxLDAPAdmins = 200
	// defaultLDAPGroupFilter 有限制群組但沒填篩選時用的
	defaultLDAPGroupFilter = "(|(member=%s)(uniqueMember=%s))"
)

var ldapAttrRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9;.-]*$`)

// normalizeLDAPConfig 去空白、網址的協定與主機轉小寫、名單轉小寫去重;用 DN 範本時不用服務帳號
func normalizeLDAPConfig(c model.LDAPConfig) model.LDAPConfig {
	for _, f := range []*string{&c.URL, &c.CACert, &c.BindDN, &c.BaseDN, &c.UserFilter, &c.UserDNTemplate, &c.IDAttr, &c.NameAttr,
		&c.MailAttr, &c.RequiredGroup, &c.GroupFilter, &c.GroupBaseDN, &c.EmailDomain} {
		*f = strings.TrimSpace(*f)
	}
	if u, err := url.Parse(c.URL); err == nil && u.Host != "" && u.User == nil {
		u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
		c.URL = strings.TrimSuffix(u.String(), "/")
	}
	if c.UserDNTemplate != "" {
		c.BindDN = ""
	}
	c.EmailDomain = strings.ToLower(strings.TrimPrefix(c.EmailDomain, "@"))
	admins := []string{}
	for _, a := range c.Admins {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" && !slices.Contains(admins, a) {
			admins = append(admins, a)
		}
	}
	c.Admins = admins
	return c
}

// validateLDAPConfig 整理過的設定能不能啟用;訊息用畫面上的欄位名稱
func validateLDAPConfig(c model.LDAPConfig) error {
	for _, v := range append([]string{c.URL, c.BindDN, c.BaseDN, c.UserFilter, c.UserDNTemplate, c.RequiredGroup, c.GroupFilter, c.GroupBaseDN, c.EmailDomain}, c.Admins...) {
		if len(v) > maxLDAPField || strings.ContainsAny(v, "\x00\r\n") {
			return fail(400, "欄位太長或含換行")
		}
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "ldap" && u.Scheme != "ldaps") || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return fail(400, "網址要寫成 ldap://主機:389 或 ldaps://主機:636")
	}
	if c.StartTLS && u.Scheme == "ldaps" {
		return fail(400, "ldaps:// 已經加密,StartTLS 只用在 ldap://")
	}
	switch {
	case c.UserDNTemplate != "":
		if !strings.Contains(c.UserDNTemplate, "%s") {
			return fail(400, "使用者 DN 範本要有 %%s(換成帳號)")
		}
	case c.BindDN == "" || c.BaseDN == "":
		return fail(400, "沒有填使用者 DN 範本時,要填服務帳號 DN 與搜尋起點(Base DN)")
	case c.UserFilter != "" && !strings.Contains(c.UserFilter, "%s"):
		return fail(400, "使用者篩選要有 %%s(換成帳號)")
	}
	for _, a := range []string{c.IDAttr, c.NameAttr, c.MailAttr} {
		if a != "" && (len(a) > 128 || !ldapAttrRe.MatchString(a)) {
			return fail(400, "屬性名稱只能用英數字、- . ;")
		}
	}
	if c.RequiredGroup != "" && c.BaseDN == "" && c.GroupBaseDN == "" {
		return fail(400, "要檢查群組時,要填群組的搜尋起點")
	}
	if !ldapauth.GroupFilterUsesUser(c.RequiredGroup, c.GroupFilter) {
		return fail(400, "群組篩選要有 %%s(換成使用者 DN),否則所有人都會通過群組限制")
	}
	if strings.ContainsAny(c.EmailDomain, "@/ ") {
		return fail(400, "Email 網域只要網域,例如 corp.example.com")
	}
	if len(c.Admins) > maxLDAPAdmins {
		return fail(400, "管理員名單太長")
	}
	return validateCAPEM(c.CACert)
}

// validateCAPEM 只收憑證(貼到私鑰就拒絕,不能存下來)
func validateCAPEM(text string) error {
	if text == "" {
		return nil
	}
	bad := fail(400, "CA 憑證要貼 PEM 內容(-----BEGIN CERTIFICATE-----),只能放憑證")
	if len(text) > maxLDAPCACert {
		return bad
	}
	rest, n := []byte(text), 0
	for {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return bad
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return bad
		}
		n++
	}
	if n == 0 || strings.TrimSpace(string(rest)) != "" {
		return bad
	}
	return nil
}

// ldapConfigFor 網頁設定 → ldapauth 的設定
func ldapConfigFor(c model.LDAPConfig, password string) ldapauth.Config {
	out := ldapauth.Config{
		URL: c.URL, StartTLS: c.StartTLS, CACertPEM: c.CACert, InsecureSkipVerify: c.InsecureSkipVerify,
		BindDN: c.BindDN, BindPassword: password, BaseDN: c.BaseDN, UserFilter: c.UserFilter, UserDNTemplate: c.UserDNTemplate,
		IDAttr: c.IDAttr, NameAttr: c.NameAttr, MailAttr: c.MailAttr, Timeout: 10 * time.Second,
		TemplateReadSelf: true, RawNonDNTemplate: true,
		RequiredGroup: c.RequiredGroup, GroupFilter: c.GroupFilter, GroupBaseDN: c.GroupBaseDN,
	}
	if out.RequiredGroup != "" && out.GroupFilter == "" {
		out.GroupFilter = defaultLDAPGroupFilter
	}
	return out
}

// buildLDAPSettings 檢查設定並建立目錄(不連線)
func (s *Service) buildLDAPSettings(c model.LDAPConfig, password string) (LDAPSettings, error) {
	if err := validateLDAPConfig(c); err != nil {
		return LDAPSettings{}, err
	}
	if c.BindDN != "" && password == "" { // 空密碼在 LDAP 是匿名 bind
		return LDAPSettings{}, fail(400, "要填服務帳號密碼")
	}
	newDir := s.NewLDAPDirectory
	if newDir == nil {
		newDir = func(cfg ldapauth.Config) (Directory, error) { return ldapauth.New(cfg) }
	}
	dir, err := newDir(ldapConfigFor(c, password))
	if err != nil {
		return LDAPSettings{}, fail(400, "LDAP 設定不完整")
	}
	return LDAPSettings{Dir: dir, Admins: c.Admins, EmailDomain: c.EmailDomain, TrustMail: c.TrustMail}, nil
}

// CanLookupDirectory 目錄能不能用服務帳號以 DN 查帳號(GitLab 併 LDAP 帳號需要)
func CanLookupDirectory(d Directory) bool {
	_, ok := d.(DirectoryLookup)
	can, has := d.(interface{ CanLookup() bool })
	return ok && (!has || can.CanLookup())
}

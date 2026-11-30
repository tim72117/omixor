package model

// LDAPConfig 從網頁設定的 LDAP 登入設定(規則在 service/ldap_settings*.go;欄位意義同 ldapauth.Config)。
// 不含服務帳號密碼:密碼另外加密存(ServerLDAP.Sealed)
type LDAPConfig struct {
	Enabled  bool   `json:"enabled"`
	URL      string `json:"url"`
	StartTLS bool   `json:"startTLS"`
	// CACert 自簽 CA 憑證的 PEM 內容(不是檔案路徑);空 = 用系統的
	CACert             string `json:"caCert"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify"`
	BindDN             string `json:"bindDN"`
	BaseDN             string `json:"baseDN"`
	UserFilter         string `json:"userFilter"`
	UserDNTemplate     string `json:"userDNTemplate"`
	IDAttr             string `json:"idAttr"`
	NameAttr           string `json:"nameAttr"`
	MailAttr           string `json:"mailAttr"`
	RequiredGroup      string `json:"requiredGroup"`
	GroupFilter        string `json:"groupFilter"`
	GroupBaseDN        string `json:"groupBaseDN"`
	// Admins 登入時升為伺服器管理員的帳號名單(只升不降)
	Admins      []string `json:"admins"`
	EmailDomain string   `json:"emailDomain"`
	TrustMail   bool     `json:"trustMail"`
}

// ServerLDAP 整台伺服器存下的 LDAP 設定(一列)
type ServerLDAP struct {
	Config LDAPConfig
	// Sealed 服務帳號密碼的密文(core/secretbox 的 v2);空 = 沒有存。絕不存明文、不回給任何呼叫端
	Sealed    string
	UpdatedAt Time
	// SetBy 最後設定的人(actor id;稽核性質,沒有外鍵)
	SetBy string
}

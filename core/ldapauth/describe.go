package ldapauth

// describe.go 給管理畫面的唯讀資訊與連線測試:不含任何密碼、服務帳號 DN、篩選或群組 DN,測試不收任何輸入

import (
	"net/url"

	"github.com/go-ldap/ldap/v3"
)

// 連線加密方式
const (
	EncryptionLDAPS    = "ldaps"
	EncryptionStartTLS = "starttls"
	EncryptionNone     = "none"
)

// Description 設定裡可以給伺服器管理員看的部分
type Description struct {
	// Server 協定與主機(不含網址裡的帳密、路徑)
	Server     string `json:"server"`
	Encryption string `json:"encryption"`
	// VerifyCert 有沒有驗證伺服器憑證(Encryption 是 none 時沒有意義)
	VerifyCert bool `json:"verifyCert"`
	// ServiceAccount 用服務帳號搜尋使用者;false = 直接用使用者身分 bind
	ServiceAccount bool `json:"serviceAccount"`
	// RequiredGroup 有沒有限制只允許某個群組
	RequiredGroup bool `json:"requiredGroup"`
}

// Describe 見 Description
func (a *Authenticator) Describe() Description {
	d := Description{Encryption: EncryptionNone, VerifyCert: !a.cfg.InsecureSkipVerify,
		ServiceAccount: a.cfg.BindDN != "", RequiredGroup: a.cfg.RequiredGroup != ""}
	if u, err := url.Parse(a.cfg.URL); err == nil {
		d.Server = u.Scheme + "://" + u.Host
		switch {
		case u.Scheme == "ldaps":
			d.Encryption = EncryptionLDAPS
		case a.cfg.StartTLS:
			d.Encryption = EncryptionStartTLS
		}
	}
	return d
}

// Check 用啟動時的設定連一次:連線(含 TLS),有服務帳號再 bind 並讀搜尋起點。錯誤是 *StageError。
// 沒有服務帳號時只能測到連線
func (a *Authenticator) Check() error {
	c, err := a.dial(a.cfg)
	if err != nil {
		return err
	}
	defer c.Close()
	if a.cfg.BindDN == "" {
		return nil
	}
	if err := c.Bind(a.cfg.BindDN, a.cfg.BindPassword); err != nil {
		return stageErr(StageServiceBind, err, "LDAP 服務帳號 bind 失敗(檢查 OMIXOR_LDAP_BIND_DN 與密碼):%w", err)
	}
	if _, err := c.Search(ldap.NewSearchRequest(a.cfg.BaseDN, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, int(a.cfg.Timeout.Seconds()), false,
		"(objectClass=*)", []string{"dn"}, nil)); err != nil {
		return stageErr(StageSearch, err, "LDAP 搜尋失敗:%w", err)
	}
	return nil
}

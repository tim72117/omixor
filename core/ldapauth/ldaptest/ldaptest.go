// Package ldaptest 假的 LDAP 目錄,給 oauth、api、service 的測試共用(只給 _test.go 匯入)。
package ldaptest

import "omixor-core/ldapauth"

// Entry 目錄裡的一個帳號
type Entry struct{ PW, Name, Mail string }

// Directory 假的 LDAP 目錄:帳號 → 密碼與資料;記下被問了幾次
type Directory struct {
	Users map[string]Entry
	Err   error // 非 nil:模擬連不上等設定問題
	Calls int
}

// Authenticate 帳號與密碼都對才回身分,否則回 ldapauth.ErrInvalidCredentials
func (d *Directory) Authenticate(username, password string) (*ldapauth.Identity, error) {
	d.Calls++
	if d.Err != nil {
		return nil, d.Err
	}
	u, ok := d.Users[username]
	if !ok || u.PW != password {
		return nil, ldapauth.ErrInvalidCredentials
	}
	return &ldapauth.Identity{ID: username, Name: u.Name, Email: u.Mail, DN: "cn=" + username}, nil
}

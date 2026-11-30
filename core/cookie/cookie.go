// Package cookie 組 http.Cookie 的欄位(HttpOnly、SameSite、Secure、__Host- 前綴);
// Secure 由呼叫端決定(各處判斷方式不同,有意不統一),這裡只負責組裝
package cookie

import "net/http"

// Opts 組 cookie 的選項;一律 HttpOnly
type Opts struct {
	SameSite http.SameSite
	// Secure 由呼叫端傳入(例如 Public 網址是 https)
	Secure bool
	// HostPrefix 名稱加 __Host- 前綴;規定要 Secure、Path=/,所以這裡會一併設好
	HostPrefix bool
}

// New 組一個 cookie;maxAge 單位秒(<0 是刪除)
func New(name, value, path string, maxAge int, o Opts) *http.Cookie {
	if o.HostPrefix {
		name, path, o.Secure = "__Host-"+name, "/", true
	}
	return &http.Cookie{Name: name, Value: value, Path: path, MaxAge: maxAge, HttpOnly: true, SameSite: o.SameSite, Secure: o.Secure}
}

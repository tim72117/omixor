// Package apitest 測試用:讓 core/api 像 server 的網頁登入層一樣認 web session cookie(模組測「只有網頁登入的人能做」)。
// 只給 _test.go 匯入。server 真正的網頁層(路由白名單、confirm、限頻、稽核)在 server/webauth.go,不在這裡模擬。
package apitest

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"omixor-core/api"
	"omixor-core/model"
	"omixor-core/service"
)

// SessionCookie 裝 web session 的 cookie 名稱
const SessionCookie = "omx_session"

// BrowserSession 掛在 api.API.Session:cookie 認證的請求帶 Browser = true,伺服器管理員降為一般成員(同 server 的網頁層)
func BrowserSession() *api.Session {
	return &api.Session{Cookie: SessionCookie, Admit: func(_ *http.Request, p *model.Principal, cookie bool) (*model.Principal, error) {
		if !cookie {
			return p, nil
		}
		q := *p
		q.Browser, q.User.Role = true, "member"
		return &q, nil
	}}
}

// WebToken 這個 omx_ token 的使用者的網頁登入 session(cookie 的值)
func WebToken(t testing.TB, svc *service.Service, omxToken string) string {
	t.Helper()
	p, err := svc.Authenticate(omxToken)
	if err != nil {
		t.Fatal(err)
	}
	r, err := svc.IssueWebSession(p.User.ID, "web", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return r.Token
}

// BrowserRequest 像畫面一樣的請求:帶 web session cookie;寫入帶 CSRF 標頭與同源 Origin。base 是測試伺服器網址
func BrowserRequest(t testing.TB, base, webToken, method, path, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: webToken})
	if method != http.MethodGet {
		req.Header.Set(api.CSRFHeader, "1")
		req.Header.Set("Origin", base)
	}
	return req
}

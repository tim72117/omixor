package service_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"omixor-core/service"
)

// 網頁 LDAP 登入:session 的裝置名稱、自己的限額、查不了目錄時的最長時間(ldapEnv 的假目錄沒有重新確認)

func TestLoginWebWithLDAPUncheckedMaxAge(t *testing.T) {
	svc, _, _ := ldapEnv(t)
	now := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	svc.Now = func() time.Time { return now }
	res, err := svc.LoginWebWithLDAP("amy", "pw-amy", "1.1.1.1", 48*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	p, err := svc.WebSession(res.Token)
	if err != nil || !strings.HasPrefix(p.Token.Device, service.WebDevicePrefix+service.LDAPIDPrefix) {
		t.Fatalf("session:%+v %v", p, err)
	}
	now = now.Add(service.DefaultUncheckedLDAPAge)
	if _, err := svc.WebSession(res.Token); service.Code(err) != 401 {
		t.Fatalf("查不了目錄要重新輸入密碼:%v", err)
	}
	// LDAP 登入停用後,之前發的 session 不能用
	now = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	svc.LDAP = nil
	if _, err := svc.WebSession(res.Token); service.Code(err) != 401 {
		t.Fatalf("沒啟用 LDAP:%v", err)
	}
}

// 密碼正確不佔名額;灌錯誤密碼的來源被擋;REST 的 LDAP 登入限額分開
func TestLoginWebWithLDAPRate(t *testing.T) {
	svc, _, _ := ldapEnv(t)
	svc.LoginPerIP, svc.LoginTotal = 3, 100
	for i := 0; i < 10; i++ {
		if _, err := svc.LoginWebWithLDAP("amy", "pw-amy", "1.1.1.1", time.Hour); err != nil {
			t.Fatalf("第 %d 次:%v", i, err)
		}
	}
	for i := 0; i < 3; i++ {
		if _, err := svc.LoginWebWithLDAP(fmt.Sprintf("x%d", i), "bad", "2.2.2.2", time.Hour); service.Code(err) != 401 {
			t.Fatalf("帳密錯:%v", err)
		}
	}
	if _, err := svc.LoginWebWithLDAP("amy", "pw-amy", "2.2.2.2", time.Hour); service.Code(err) != 429 {
		t.Fatalf("這個來源要被擋:%v", err)
	}
	if _, err := svc.LoginWithLDAP("amy", "pw-amy", "", "2.2.2.2"); err != nil {
		t.Fatalf("REST 的限額分開:%v", err)
	}
}

// 驗證進行中 LDAP 設定改了:REST 的 token 登入也不發 token
func TestLoginWithLDAPSettingsChangedInFlight(t *testing.T) {
	e := newSettingsEnv(t)
	if _, err := e.save(goodInput()); err != nil {
		t.Fatal(err)
	}
	_, before := e.svc.LDAPSnapshot()
	e.dirs.during = func() {
		in := goodInput()
		in.Config.URL = "ldaps://other.example.test:636"
		in.CurrentUsername, in.CurrentPassword = "boss", "pw-boss"
		if _, err := e.save(in); err != nil {
			t.Error(err)
		}
	}
	res, err := e.svc.LoginWithLDAP("carol", "pw-c", "mac", "2.2.2.2")
	if service.Code(err) != 409 || res != nil {
		t.Fatalf("要拒絕:%+v %v", res, err)
	}
	if _, after := e.svc.LDAPSnapshot(); after == before || after == "" {
		t.Fatalf("世代要換:%q %q", before, after)
	}
	u, err := e.st.UserByEvoleapID("ldap:carol")
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := e.st.ListTokens(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range tokens {
		if tk.UserID == u.ID {
			t.Fatalf("留下可用的 token:%+v", tk)
		}
	}
	// 重開伺服器讀到同一份設定:世代不變(進行中的 OAuth 確認頁仍然有效)
	_, now := e.svc.LDAPSnapshot()
	again := e.service()
	again.LoadStoredLDAP(t.Logf)
	if _, g := again.LDAPSnapshot(); g != now {
		t.Fatalf("重開後世代不同:%q %q", g, now)
	}
	if _, err := e.svc.LoginWithLDAP("carol", "pw-c", "mac", "2.2.2.2"); err != nil {
		t.Fatalf("之後照常:%v", err)
	}
}

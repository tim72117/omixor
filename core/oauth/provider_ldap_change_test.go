package oauth

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"omixor-core/ldapauth"
	"omixor-core/model"
	"omixor-core/service"
)

// 同意頁的 LDAP 登入途中或確認前,網頁的 LDAP 設定改了(換目錄):不簽發授權碼

// hookDir 驗證進行中先做一次 during
type hookDir struct {
	service.Directory
	during *func()
}

func (d hookDir) Authenticate(u, p string) (*ldapauth.Identity, error) {
	if f := *d.during; f != nil {
		*d.during = nil
		f()
	}
	return d.Directory.Authenticate(u, p)
}

func TestLDAPProviderSettingsChanged(t *testing.T) {
	var during func()
	e := newLDAPEnv(t, nil)
	e.svc.NewLDAPDirectory = func(ldapauth.Config) (service.Directory, error) { return hookDir{amyDir(), &during}, nil }
	at := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	change := func(url string) {
		at = at.Add(time.Minute)
		row := model.ServerLDAP{Config: model.LDAPConfig{Enabled: true, URL: url, UserDNTemplate: "uid=%s,dc=x", BaseDN: "dc=x"}, UpdatedAt: model.Time{Time: at}}
		if err := e.svc.Store.SaveServerLDAP(row); err != nil {
			t.Fatal(err)
		}
		e.svc.LoadStoredLDAP(t.Logf)
	}
	change("ldaps://one.example.test:636")
	if e.svc.LDAPSettings().Dir == nil {
		t.Fatal("測試設定沒有生效")
	}
	e.consent()
	confirm := func() (int, string) {
		t.Helper()
		w := e.ldapLogin("amy", "pw-amy")
		m := txnRE.FindStringSubmatch(w.Body.String())
		if m == nil {
			t.Fatalf("要有確認頁:%d %s", w.Code, w.Body.String())
		}
		return 0, m[1]
	}
	allow := func(txn string) (int, string) {
		w := e.serve(e.h, "POST", "/oauth/ldap/confirm", url.Values{"txn": {txn}, "action": {"allow"}}.Encode())
		return w.Code, w.Header().Get("Location")
	}

	_, txn := confirm()
	change("ldaps://two.example.test:636")
	if code, loc := allow(txn); code != http.StatusBadRequest || loc != "" {
		t.Fatalf("確認前改了設定:%d %s", code, loc)
	}

	during = func() { change("ldaps://three.example.test:636") }
	if w := e.ldapLogin("amy", "pw-amy"); w.Code != 409 || txnRE.MatchString(w.Body.String()) {
		t.Fatalf("驗證途中改了設定:%d %s", w.Code, w.Body.String())
	}

	_, txn = confirm()
	if code, loc := allow(txn); code != http.StatusSeeOther {
		t.Fatalf("沒改設定照常:%d %s", code, loc)
	}
}

package service_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// ldapAdmin 存好 LDAP 設定後,以目錄帳號 boss 登入網頁的伺服器管理員
func (e *settingsEnv) ldapAdmin(t *testing.T) *model.Principal {
	t.Helper()
	e.mustSave(t, goodInput())
	res, err := e.svc.LoginWebWithLDAP("boss", "pw-boss", "2.2.2.2", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.WebSession(res.Token)
	if err != nil {
		t.Fatal(err)
	}
	p.Browser = true
	return p
}

func selfInput(username, password string) service.LDAPSettingsInput {
	in := goodInput()
	in.CurrentUsername, in.CurrentPassword = username, password
	return in
}

func TestLDAPSaveNeedsOwnPassword(t *testing.T) {
	e := newSettingsEnv(t)
	boss := e.ldapAdmin(t)
	v, err := e.svc.LDAPAdminSettings(boss)
	if err != nil || v.Reauth == nil || v.Reauth.Method != service.ReauthPassword || v.Reauth.Account != "boss" {
		t.Fatalf("畫面要知道怎麼確認:%+v %v", v.Reauth, err)
	}
	e.svc.LDAPMaxFailures = 100 // 這裡不測鎖定
	before, _ := e.st.GetServerLDAP()
	off := service.LDAPSettingsInput{}
	for name, in := range map[string]service.LDAPSettingsInput{
		"沒給密碼":      selfInput("", ""),
		"密碼錯":       selfInput("", "nope-SECRET"),
		"別人的帳密":     selfInput("carol", "pw-c"),
		"停用也要":      off,
		"停用時密碼錯":    {CurrentPassword: "nope-SECRET"},
		"拿測試帳密當確認":  goodInput(),
		"別人帳號配自己密碼": selfInput("carol", "pw-boss"),
	} {
		_, err := e.svc.SaveLDAPSettings(boss, in, "1.1.1.1")
		if statusOf(err) != 400 {
			t.Errorf("%s:%v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "nope-SECRET") {
			t.Errorf("%s:錯誤不能帶密碼", name)
		}
	}
	if after, _ := e.st.GetServerLDAP(); !after.UpdatedAt.Equal(before.UpdatedAt.Time) || !after.Config.Enabled {
		t.Fatal("確認失敗不能改任何東西")
	}
	if _, err := e.svc.SaveLDAPSettings(boss, selfInput("", "pw-boss"), "1.1.1.1"); err != nil {
		t.Fatal("密碼對了要能存:", err)
	}
	audit, err := e.st.ListAudit(100)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(audit)
	for _, secret := range []string{"pw-boss", "nope-SECRET", "pw-c"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("稽核不能有密碼 %s", secret)
		}
	}
	if !strings.Contains(string(b), `"reauth":"password"`) {
		t.Fatal("稽核要記確認方式")
	}
}

// 密碼只向目前生效的目錄確認:正要儲存的那份(別的伺服器、帳密不同)不算數
func TestLDAPSaveReauthUsesCurrentDirectory(t *testing.T) {
	e := newSettingsEnv(t)
	boss := e.ldapAdmin(t)
	built := len(e.dirs.built)
	in := selfInput("", "nope")
	in.Config.URL, in.BindPassword = "ldaps://evil.test:636", "x"
	if _, err := e.svc.SaveLDAPSettings(boss, in, "1.1.1.1"); statusOf(err) != 400 {
		t.Fatal(err)
	}
	if len(e.dirs.built) != built {
		t.Fatal("確認沒過就不能建候選目錄")
	}
}

// 失敗鎖定:和登入同一份;LDAP 設定的測試登入清掉帳號那份,也不能讓確認密碼多猜
func TestLDAPSaveReauthLockout(t *testing.T) {
	e := newSettingsEnv(t)
	boss := e.ldapAdmin(t)
	for i := 0; i < 5; i++ {
		if _, err := e.svc.SaveLDAPSettings(boss, selfInput("", "nope"), "1.1.1.1"); statusOf(err) != 400 {
			t.Fatalf("第 %d 次:%v", i, err)
		}
	}
	if _, err := e.svc.LoginWithLDAP("boss", "pw-boss", "", "9.9.9.9"); statusOf(err) != 429 {
		t.Fatalf("登入也要鎖:%v", err)
	}
	if _, err := e.svc.SaveLDAPSettings(boss, selfInput("", "pw-boss"), "1.1.1.1"); statusOf(err) != 429 {
		t.Fatalf("確認要鎖:%v", err)
	}
	// 換個寫法(目錄用別的欄位登入時)也算在同一位使用者頭上
	if _, err := e.svc.SaveLDAPSettings(boss, selfInput("other-name", "nope"), "1.1.1.1"); statusOf(err) != 429 {
		t.Fatalf("換帳號寫法不能多猜:%v", err)
	}
}

func TestLDAPSaveReauthDirectoryUnavailable(t *testing.T) {
	e := newSettingsEnv(t)
	boss := e.ldapAdmin(t)
	// 目錄故障(目前生效的那個目錄)
	e.dirs.broken = errors.New("dial tcp 10.0.0.9:636: refused")
	broken := e.service()
	broken.LoadStoredLDAP(t.Logf)
	for i := 0; i < 8; i++ { // 沒驗到密碼不算失敗
		_, err := broken.SaveLDAPSettings(boss, selfInput("", "pw-boss"), "1.1.1.1")
		if statusOf(err) != 502 || strings.Contains(err.Error(), "10.0.0.9") {
			t.Fatalf("目錄故障:%v", err)
		}
	}
	e.dirs.broken = nil
	// 存的設定壞掉(沒有金鑰)= 沒有目錄:LDAP 帳號不能改,evoleap 管理員可以(救援路徑)
	noKey := e.service()
	noKey.Secrets = nil
	noKey.LoadStoredLDAP(t.Logf)
	if _, err := noKey.SaveLDAPSettings(boss, selfInput("", "pw-boss"), "1.1.1.1"); statusOf(err) != 409 {
		t.Fatalf("沒有目錄:%v", err)
	}
	if v, err := noKey.LDAPAdminSettings(boss); err != nil || v.Reauth.Method != service.ReauthUnavailable {
		t.Fatalf("%+v %v", v, err)
	}
	noKey.Secrets = e.box
	if _, err := noKey.SaveLDAPSettings(e.root, goodInput(), "1.1.1.1"); err != nil {
		t.Fatal("evoleap 管理員要能修好:", err)
	}
}

func TestLDAPSaveEvoleapNeedsRecentLogin(t *testing.T) {
	e := newSettingsEnv(t)
	v, err := e.svc.LDAPAdminSettings(e.root)
	if err != nil || v.Reauth.Method != service.ReauthRecentLogin || v.Reauth.Until == nil {
		t.Fatalf("%+v %v", v.Reauth, err)
	}
	old, unknown := *e.root, *e.root
	old.Token.CreatedAt = model.Time{Time: old.Token.CreatedAt.Add(-11 * time.Minute)}
	unknown.Token = model.Token{}
	for name, p := range map[string]*model.Principal{"登入太久": &old, "不知道怎麼登入的": &unknown} {
		if _, err := e.svc.SaveLDAPSettings(p, goodInput(), "1.1.1.1"); statusOf(err) != 409 {
			t.Errorf("%s:%v", name, err)
		}
	}
	e.wantNothingStored(t)
	e.mustSave(t, goodInput())
	if _, err := e.svc.SaveLDAPSettings(&old, service.LDAPSettingsInput{}, "1.1.1.1"); statusOf(err) != 409 || e.svc.LDAPSettings().Dir == nil {
		t.Fatalf("停用也要剛登入:%v", err)
	}
}

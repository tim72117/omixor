package service_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/ldapauth"
	"omixor-core/ldapauth/ldaptest"
	"omixor-core/model"
	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
	"omixor-core/storetest"
)

// 網頁設定 LDAP(目錄是假的)

const ldapSetPW = "svc-SECRETPASSWORD"

// settingsDirs 假的目錄工廠:記下每次建目錄的設定;換掉預設目錄內容要在開始用之前
type settingsDirs struct {
	mu     sync.Mutex
	built  []ldapauth.Config
	broken error
	// during 下一次目錄驗證進行中要做的事(只做一次)
	during func()
}

type lockedDir struct {
	f *settingsDirs
	d *ldaptest.Directory
}

func (l lockedDir) Authenticate(u, p string) (*ldapauth.Identity, error) {
	l.f.mu.Lock()
	during := l.f.during
	l.f.during = nil
	l.f.mu.Unlock()
	if during != nil {
		during()
	}
	l.f.mu.Lock()
	defer l.f.mu.Unlock()
	return l.d.Authenticate(u, p)
}

func (f *settingsDirs) new(c ldapauth.Config) (service.Directory, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.built = append(f.built, c)
	return lockedDir{f, &ldaptest.Directory{Err: f.broken, Users: map[string]ldaptest.Entry{
		"boss":  {PW: "pw-boss", Name: "Boss", Mail: "boss@corp.test"},
		"carol": {PW: "pw-c", Name: "Carol", Mail: "carol@corp.test"},
		"eve":   {PW: "pw-e", Name: "Eve", Mail: "root@x.test"},
	}}}, nil
}

type settingsEnv struct {
	svc  *service.Service
	st   store.Store
	dirs *settingsDirs
	root *model.Principal
	box  secretbox.Box
}

func testBox(t *testing.T, b byte, old ...[]byte) secretbox.Box {
	t.Helper()
	box, err := secretbox.NewAES([]byte(strings.Repeat(string(b), 32)), old...)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func newSettingsEnv(t *testing.T) *settingsEnv {
	t.Helper()
	st := storetest.New(t)
	e := &settingsEnv{st: st, dirs: &settingsDirs{}, box: testBox(t, 'k')}
	e.svc = e.service()
	e.svc.LoadStoredLDAP(t.Logf)
	if err := st.SaveUser(model.User{ID: "u_root", EvoleapID: "ev-root", Email: "root@x.test", Role: "admin", CreatedAt: model.Now()}); err != nil {
		t.Fatal(err)
	}
	u, err := st.UserByID("u_root")
	if err != nil {
		t.Fatal(err)
	}
	// 剛用 evoleap 登入網頁的 session(儲存前的重新確認見 reauth.go)
	e.root = &model.Principal{User: *u, Browser: true, Via: model.ViaLogin,
		Token: model.Token{ID: "t_root", Device: service.WebDevicePrefix + u.Email, Web: true, CreatedAt: model.Now()}}
	return e
}

// service 同一個資料庫上的一個「伺服器行程」
func (e *settingsEnv) service() *service.Service {
	return &service.Service{Store: e.st, Evoleap: "https://evoleap.test", Secrets: e.box, NewLDAPDirectory: e.dirs.new,
		TTL: time.Hour, LoginPerIP: 100000, LoginTotal: 100000}
}

func goodInput() service.LDAPSettingsInput {
	return service.LDAPSettingsInput{
		Config: model.LDAPConfig{Enabled: true, URL: "ldaps://dir.example.test:636", BindDN: "cn=svc,dc=x", BaseDN: "dc=x",
			Admins: []string{"Boss"}},
		BindPassword: ldapSetPW, TestUsername: "boss", TestPassword: "pw-boss",
	}
}

func (e *settingsEnv) save(in service.LDAPSettingsInput) (*service.LDAPSettingsView, error) {
	return e.svc.SaveLDAPSettings(e.root, in, "1.1.1.1")
}

func (e *settingsEnv) mustSave(t *testing.T, in service.LDAPSettingsInput) *service.LDAPSettingsView {
	t.Helper()
	v, err := e.save(in)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (e *settingsEnv) wantNothingStored(t *testing.T) {
	t.Helper()
	if _, err := e.st.GetServerLDAP(); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("不能存下任何東西:%v", err)
	}
	if e.svc.LDAPSettings().Dir != nil {
		t.Fatal("不能套用")
	}
}

func wantNoSecret(t *testing.T, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{ldapSetPW, "pw-boss", "v2:"} {
		if strings.Contains(string(b), bad) {
			t.Fatalf("不能帶 %s:%s", bad, b)
		}
	}
}

func TestLDAPSettingsOnlyWebServerAdmin(t *testing.T) {
	e := newSettingsEnv(t)
	cli, member, ro, oauth := *e.root, *e.root, *e.root, *e.root
	cli.Browser = false // omx_ token
	member.User.Role = "member"
	ro.ReadOnly = true
	oauth.Via, oauth.ReadOnly = model.ViaOAuth, true
	agent := *e.root
	agent.Agent = &model.AgentIdentity{}
	for name, p := range map[string]*model.Principal{"token": &cli, "成員": &member, "唯讀": &ro, "OAuth": &oauth, "角色": &agent, "nil": nil} {
		if _, err := e.svc.LDAPAdminSettings(p); statusOf(err) != 403 {
			t.Errorf("%s 讀:%v", name, err)
		}
		if _, err := e.svc.SaveLDAPSettings(p, goodInput(), "1.1.1.1"); statusOf(err) != 403 {
			t.Errorf("%s 存:%v", name, err)
		}
		if _, err := e.svc.TestLDAPSettings(p, goodInput(), "1.1.1.1"); statusOf(err) != 403 {
			t.Errorf("%s 測:%v", name, err)
		}
	}
	e.wantNothingStored(t)
}

func TestLDAPSettingsUnmanagedAndEnv(t *testing.T) {
	e := newSettingsEnv(t)
	plain := e.service()
	if _, err := plain.LDAPAdminSettings(e.root); statusOf(err) != 404 {
		t.Fatalf("沒啟用這個功能:%v", err)
	}
	plain.UseEnvLDAP(service.EnvLDAP{Vars: []string{"OMIXOR_LDAP_URL"}, Config: model.LDAPConfig{Enabled: true, URL: "ldap://env:389"}})
	v, err := plain.LDAPAdminSettings(e.root)
	if err != nil || v.Source != service.LDAPSourceEnv || v.Editable || len(v.EnvVars) != 1 || len(v.Warnings) != 1 {
		t.Fatalf("環境變數:%+v %v", v, err)
	}
	if _, err := plain.SaveLDAPSettings(e.root, goodInput(), "1.1.1.1"); statusOf(err) != 409 {
		t.Fatalf("唯讀:%v", err)
	}
	if _, err := plain.TestLDAPSettings(e.root, goodInput(), "1.1.1.1"); statusOf(err) != 409 {
		t.Fatalf("唯讀:%v", err)
	}
	e.wantNothingStored(t)
}

func TestLDAPSettingsSaveRequiresAdminTestLogin(t *testing.T) {
	e := newSettingsEnv(t)
	for name, mod := range map[string]func(*service.LDAPSettingsInput){
		"沒給測試帳密": func(in *service.LDAPSettingsInput) { in.TestPassword = "" },
		"密碼錯":    func(in *service.LDAPSettingsInput) { in.TestPassword = "nope" },
		"不是管理員":  func(in *service.LDAPSettingsInput) { in.TestUsername, in.TestPassword = "carol", "pw-c" },
		"email 被別的身分用": func(in *service.LDAPSettingsInput) {
			in.Config.Admins, in.TestUsername, in.TestPassword = []string{"eve"}, "eve", "pw-e"
		},
		"沒給服務帳號密碼": func(in *service.LDAPSettingsInput) { in.BindPassword = "" },
		"網址帶帳密":    func(in *service.LDAPSettingsInput) { in.Config.URL = "ldaps://a:b@dir.example.test" },
		"不是 LDAP":  func(in *service.LDAPSettingsInput) { in.Config.URL = "http://dir.example.test" },
	} {
		in := goodInput()
		mod(&in)
		if _, err := e.save(in); statusOf(err) != 400 {
			t.Errorf("%s:%v", name, err)
		}
	}
	e.dirs.broken = errors.New("dial tcp 10.0.0.9:636: refused")
	if _, err := e.save(goodInput()); statusOf(err) != 502 || strings.Contains(err.Error(), "10.0.0.9") {
		t.Fatalf("目錄故障:%v", err)
	}
	e.dirs.broken = nil
	e.wantNothingStored(t)
	// 測試帳號沒有因此被建出來
	if _, err := e.st.UserByEvoleapID("ldap:boss"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("儲存不建使用者:%v", err)
	}
	e.svc.Secrets = nil
	if _, err := e.save(goodInput()); statusOf(err) != 503 {
		t.Fatalf("沒金鑰不能存密碼:%v", err)
	}
	e.wantNothingStored(t)
}

func TestLDAPSettingsSaveAppliesAndHidesPassword(t *testing.T) {
	e := newSettingsEnv(t)
	res, err := e.svc.TestLDAPSettings(e.root, goodInput(), "1.1.1.1")
	if err != nil || !res.OK || !res.Admin || res.Account != "boss" || res.Email != "boss@corp.test" {
		t.Fatalf("測試:%+v %v", res, err)
	}
	e.wantNothingStored(t)
	in := goodInput()
	in.TestPassword = "nope"
	if res, err = e.svc.TestLDAPSettings(e.root, in, "1.1.1.1"); err != nil || res.OK || res.Message == "" {
		t.Fatalf("測試失敗在結果裡:%+v %v", res, err)
	}

	v := e.mustSave(t, goodInput())
	if v.Source != service.LDAPSourceStored || !v.Active || !v.HasBindPassword || v.Config.Admins[0] != "boss" {
		t.Fatalf("%+v", v)
	}
	wantNoSecret(t, v)
	row, err := e.st.GetServerLDAP()
	if err != nil || row.Sealed == "" || strings.Contains(row.Sealed, ldapSetPW) {
		t.Fatalf("要存密文:%+v %v", row, err)
	}
	wantNoSecret(t, row.Config)
	audit, err := e.st.ListAudit(50)
	if err != nil {
		t.Fatal(err)
	}
	wantNoSecret(t, audit)
	if b, _ := json.Marshal(audit); !strings.Contains(string(b), "auth.ldap.settings.save") {
		t.Fatalf("要寫稽核:%s", b)
	}
	// 不用重啟就能登入;管理員名單生效
	login, err := e.svc.LoginWithLDAP("boss", "pw-boss", "", "2.2.2.2")
	if err != nil || login.User.Role != "admin" {
		t.Fatalf("登入:%+v %v", login, err)
	}
	// 重新儲存:LDAP 的網頁 session 撤銷
	web, err := e.svc.LoginWebWithLDAP("boss", "pw-boss", "2.2.2.2", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	in = goodInput()
	in.BindPassword = "" // 連線目標沒變:沿用存的
	e.mustSave(t, in)
	if got := e.dirs.built[len(e.dirs.built)-1].BindPassword; got != ldapSetPW {
		t.Fatalf("沿用的密碼:%q", got)
	}
	if _, err := e.svc.WebSession(web.Token); statusOf(err) != 401 {
		t.Fatalf("舊的 session 要失效:%v", err)
	}
}

func TestLDAPSettingsStoredPasswordNeverGoesElsewhere(t *testing.T) {
	e := newSettingsEnv(t)
	e.mustSave(t, goodInput())
	ca := testCAPEM(t)
	for name, mod := range map[string]func(*model.LDAPConfig){
		"網址":   func(c *model.LDAPConfig) { c.URL = "ldaps://evil.test:636" },
		"連接埠":  func(c *model.LDAPConfig) { c.URL = "ldaps://dir.example.test:1636" },
		"協定":   func(c *model.LDAPConfig) { c.URL = "ldap://dir.example.test:636" },
		"跳過驗證": func(c *model.LDAPConfig) { c.InsecureSkipVerify = true },
		"CA":   func(c *model.LDAPConfig) { c.CACert = ca },
		"服務帳號": func(c *model.LDAPConfig) { c.BindDN = "cn=other,dc=x" },
	} {
		in := goodInput()
		in.BindPassword = ""
		mod(&in.Config)
		before := len(e.dirs.built)
		if _, err := e.save(in); statusOf(err) != 400 {
			t.Errorf("%s 存:%v", name, err)
		}
		if _, err := e.svc.TestLDAPSettings(e.root, in, "1.1.1.1"); statusOf(err) != 400 {
			t.Errorf("%s 測:%v", name, err)
		}
		if len(e.dirs.built) != before {
			t.Errorf("%s:不能拿存的密碼建目錄", name)
		}
	}
	row, _ := e.st.GetServerLDAP()
	if row.Config.URL != "ldaps://dir.example.test:636" {
		t.Fatalf("設定不能變:%+v", row.Config)
	}
	// 資料庫裡的目標被改掉:密文解不開
	moved := *row
	moved.Config.URL = "ldaps://evil.test:636"
	if err := e.st.SaveServerLDAP(moved); err != nil {
		t.Fatal(err)
	}
	other := e.service()
	before := len(e.dirs.built)
	other.LoadStoredLDAP(t.Logf)
	if other.LDAPSettings().Dir != nil || len(e.dirs.built) != before {
		t.Fatal("換了目標的密文不能用")
	}
}

func TestLDAPSettingsDisable(t *testing.T) {
	e := newSettingsEnv(t)
	off := service.LDAPSettingsInput{Config: model.LDAPConfig{URL: "ldaps://evil.test"}}
	if _, err := e.save(off); statusOf(err) != 400 {
		t.Fatalf("沒存過:%v", err)
	}
	e.mustSave(t, goodInput())
	// 沒有別的方式能進來的管理員:不能停用
	e.svc.Evoleap = ""
	if _, err := e.save(off); statusOf(err) != 400 {
		t.Fatalf("沒有 evoleap:%v", err)
	}
	e.svc.Evoleap = "https://evoleap.test"
	u, _ := e.st.UserByID("u_root")
	u.EvoleapID = "ldap:root"
	if err := e.st.SaveUser(*u); err != nil {
		t.Fatal(err)
	}
	if _, err := e.save(off); statusOf(err) != 400 || e.svc.LDAPSettings().Dir == nil {
		t.Fatalf("管理員只有 LDAP 身分:%v", err)
	}
	u.EvoleapID = "ev-root"
	if err := e.st.SaveUser(*u); err != nil {
		t.Fatal(err)
	}
	v := e.mustSave(t, off)
	if v.Active || v.Config.Enabled || v.Config.URL != "ldaps://dir.example.test:636" || !v.HasBindPassword {
		t.Fatalf("停用只改開關:%+v", v)
	}
	if _, err := e.svc.LoginWithLDAP("boss", "pw-boss", "", "2.2.2.2"); statusOf(err) != 404 {
		t.Fatalf("停用後:%v", err)
	}
	in := goodInput()
	in.BindPassword = ""
	if v = e.mustSave(t, in); !v.Active {
		t.Fatalf("重新啟用:%+v", v)
	}
}

func TestLDAPSettingsGitLabLinkNeedsLookup(t *testing.T) {
	e := newSettingsEnv(t)
	e.svc.GitLab = &service.GitLabLogin{LinkLDAP: true}
	if _, err := e.save(goodInput()); statusOf(err) != 400 { // 假目錄不能用 DN 查
		t.Fatalf("%v", err)
	}
	e.wantNothingStored(t)
}

func TestLDAPSettingsTestSharesLockout(t *testing.T) {
	e := newSettingsEnv(t)
	in := goodInput()
	in.TestPassword = "nope"
	for i := 0; i < 5; i++ {
		if res, err := e.svc.TestLDAPSettings(e.root, in, "1.1.1.1"); err != nil || res.OK {
			t.Fatalf("%+v %v", res, err)
		}
	}
	if _, err := e.svc.TestLDAPSettings(e.root, goodInput(), "1.1.1.1"); statusOf(err) != 429 {
		t.Fatalf("要鎖定:%v", err)
	}
	if _, err := e.save(goodInput()); statusOf(err) != 429 {
		t.Fatalf("儲存也一樣:%v", err)
	}
	e.wantNothingStored(t)
}

// 測試登入成功不能解開正在累積(或已經)的鎖定:測的是別的候選目錄
func TestLDAPSettingsTestLoginKeepsLockout(t *testing.T) {
	e := newSettingsEnv(t)
	e.mustSave(t, goodInput())
	fail := func(n int) {
		for range n {
			if _, err := e.svc.LoginWithLDAP("carol", "wrong", "", "2.2.2.2"); statusOf(err) != 401 {
				t.Fatalf("%v", err)
			}
		}
	}
	fail(4)
	in := goodInput()
	in.TestUsername, in.TestPassword = "carol", "pw-c"
	if res, err := e.svc.TestLDAPSettings(e.root, in, "1.1.1.1"); err != nil || !res.OK {
		t.Fatalf("%+v %v", res, err)
	}
	fail(1)
	if _, err := e.svc.LoginWithLDAP("carol", "pw-c", "", "2.2.2.2"); statusOf(err) != 429 {
		t.Fatalf("測試登入不能清掉失敗次數:%v", err)
	}
}

// 登入途中換了目錄或停用 LDAP:用舊設定驗過的不能拿到網頁 session
func TestLDAPWebLoginAcrossSettingsChange(t *testing.T) {
	for name, change := range map[string]func(e *settingsEnv, t *testing.T){
		"換設定": func(e *settingsEnv, t *testing.T) {
			in := goodInput()
			in.Config.EmailDomain = "other.test"
			e.mustSave(t, in)
		},
		"停用": func(e *settingsEnv, t *testing.T) { e.mustSave(t, service.LDAPSettingsInput{}) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newSettingsEnv(t)
			e.mustSave(t, goodInput())
			e.dirs.during = func() { change(e, t) }
			res, err := e.svc.LoginWebWithLDAP("carol", "pw-c", "2.2.2.2", time.Hour)
			if statusOf(err) != 409 || res != nil {
				t.Fatalf("要拒絕:%+v %v", res, err)
			}
			u, err := e.st.UserByEvoleapID(service.LDAPIDPrefix + "carol")
			if err != nil {
				t.Fatal(err)
			}
			tokens, err := e.st.ListTokens(time.Now())
			if err != nil {
				t.Fatal(err)
			}
			for _, tk := range tokens {
				if tk.UserID == u.ID {
					t.Fatalf("不能留下能用的 session:%+v", tk)
				}
			}
		})
	}
}

// 第一次登入建立使用者的稽核要署得上名(要在使用者存好之後寫)
func TestUserCreatedAuditHasActor(t *testing.T) {
	e := newSettingsEnv(t)
	e.mustSave(t, goodInput())
	res, err := e.svc.LoginWithLDAP("carol", "pw-c", "", "2.2.2.2")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := e.st.ListAudit(50)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range entries {
		if a.Action == "user.created" {
			if a.Actor != res.User.ActorID || a.Actor == "" {
				t.Fatalf("要記到本人:%+v", a)
			}
			return
		}
	}
	t.Fatal("沒有 user.created")
}

func TestLDAPSettingsRestartAndBrokenConfig(t *testing.T) {
	e := newSettingsEnv(t)
	e.mustSave(t, goodInput())

	again := e.service()
	again.LoadStoredLDAP(t.Logf)
	if again.LDAPSettings().Dir == nil || !again.StoredLDAPManaged() {
		t.Fatal("重開後要套用")
	}
	for name, box := range map[string]secretbox.Box{"沒金鑰": nil, "金鑰換了": testBox(t, 'z')} {
		broken := e.service()
		broken.Secrets = box
		var logs []string
		broken.LoadStoredLDAP(func(f string, a ...any) { logs = append(logs, f) })
		v, err := broken.LDAPAdminSettings(e.root)
		if err != nil || v.Active || v.Problem == "" || len(logs) == 0 || broken.LDAPSettings().Dir != nil {
			t.Fatalf("%s:%+v %v %v", name, v, err, logs)
		}
	}
	row, _ := e.st.GetServerLDAP()
	row.Config.URL = "nonsense"
	if err := e.st.SaveServerLDAP(*row); err != nil {
		t.Fatal(err)
	}
	broken := e.service()
	broken.LoadStoredLDAP(t.Logf)
	if broken.LDAPSettings().Dir != nil {
		t.Fatal("內容不對不能啟用")
	}
}

func TestLDAPSettingsReseal(t *testing.T) {
	e := newSettingsEnv(t)
	if found, _, err := service.ResealLDAPPassword(e.st, e.box); found || err != nil {
		t.Fatal(found, err)
	}
	e.mustSave(t, goodInput())
	next := testBox(t, 'n', []byte(strings.Repeat("k", 32)))
	for _, want := range []bool{true, false} {
		found, changed, err := service.ResealLDAPPassword(e.st, next)
		if err != nil || !found || changed != want {
			t.Fatal(found, changed, err)
		}
	}
	e.box = testBox(t, 'n') // 舊金鑰拿掉
	again := e.service()
	again.LoadStoredLDAP(t.Logf)
	if again.LDAPSettings().Dir == nil {
		t.Fatal("換金鑰後要還能用")
	}
}

// 儲存和登入、讀設定並行(用 -race 跑)
func TestLDAPSettingsConcurrentApply(t *testing.T) {
	e := newSettingsEnv(t)
	e.mustSave(t, goodInput())
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				set := e.svc.LDAPSettings()
				_ = len(set.Admins) + len(set.EmailDomain)
				_, _ = e.svc.AuthStatus(e.root)
				_, _ = e.svc.LDAPAdminSettings(e.root)
				_, _ = e.svc.LoginWithLDAP("carol", "pw-c", "", "3.3.3.3")
			}
		}()
	}
	for i := 0; i < 5; i++ {
		in := goodInput()
		in.Config.TrustMail = i%2 == 0
		e.mustSave(t, in)
		e.mustSave(t, service.LDAPSettingsInput{})
	}
	close(stop)
	wg.Wait()
}

func testCAPEM(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test ca"}, IsCA: true,
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestLDAPSettingsCACertIsPEMText(t *testing.T) {
	e := newSettingsEnv(t)
	ca := testCAPEM(t)
	for _, bad := range []string{"/etc/ssl/ca.pem", ca + "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n",
		"-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"} {
		in := goodInput()
		in.Config.CACert = bad
		if _, err := e.save(in); statusOf(err) != 400 {
			t.Errorf("%q:%v", bad, err)
		}
	}
	in := goodInput()
	in.Config.CACert = ca
	e.mustSave(t, in)
	got := e.dirs.built[len(e.dirs.built)-1]
	if got.CACert != "" || got.CACertPEM == "" {
		t.Fatalf("只給 PEM 內容,不給路徑:%+v", got.CACert)
	}
}

func TestLDAPSettingsGroupFilterMustNameUser(t *testing.T) {
	e := newSettingsEnv(t)
	in := goodInput()
	in.Config.RequiredGroup, in.Config.GroupFilter = "cn=ops,dc=x", "(objectClass=group)"
	if _, err := e.save(in); statusOf(err) != 400 {
		t.Fatalf("要拒絕:%v", err)
	}
	e.wantNothingStored(t)
}

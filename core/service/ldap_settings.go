package service

// ldap_settings.go 伺服器管理員在網頁看與改 LDAP 登入設定:狀態、啟動時載入、套用、讀取。
// 儲存與測試在 ldap_settings_save.go,設定的檢查與建立目錄在 ldap_settings_build.go。
//
//   - 宿主啟動時二選一:UseEnvLDAP(有設 OMIXOR_LDAP_URL:環境變數優先,網頁唯讀)或 LoadStoredLDAP(網頁可以設定)。
//     兩個都沒呼叫(例如 omixor-local)= 沒有這個功能(404)
//   - 套用不用重啟:目前生效的整組設定放在 atomic 指標(ldapLive),LDAPSettings() 每次現取;
//     網頁模式不改 Service 的 LDAP* 欄位(那些只在啟動、還沒服務請求之前寫)
//   - 存的設定有問題(解不開密碼、內容不對)不讓啟動失敗:LDAP 登入當作沒啟用,原因記 log,畫面看得到
//   - 只有瀏覽器登入的伺服器管理員能呼叫(needWebServerAdmin):omx_ token、角色憑證、OAuth 都不行
//   - 服務帳號密碼用 s.Secrets 加密存(secretbox v2,context 綁網址、TLS 設定、服務帳號 DN:換了連線目標解不開),
//     寫入後任何回應、log、稽核都沒有它

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"strings"

	"omixor-core/model"
	"omixor-core/secretbox"
	"omixor-core/store"
)

// LDAP 設定的來源
const (
	LDAPSourceNone   = "none"   // 沒設定過
	LDAPSourceEnv    = "env"    // 環境變數(網頁唯讀)
	LDAPSourceStored = "stored" // 網頁存的
)

// EnvLDAP 環境變數設定的 LDAP(UseEnvLDAP;只給畫面顯示)
type EnvLDAP struct {
	// Vars 有設的環境變數名稱
	Vars []string
	// Config 生效的值(不含密碼;CA 憑證檔路徑不帶)
	Config model.LDAPConfig
}

// ldapManagement 這台伺服器的 LDAP 設定怎麼管;env、web 只在啟動時寫
type ldapManagement struct {
	web bool     // 網頁可以設定
	env *EnvLDAP // 非 nil = 環境變數優先
}

// ldapState 網頁模式下目前生效的設定
type ldapState struct {
	set LDAPSettings
	// generation 由存下的設定算出(見 ldapGeneration),同一份設定重開伺服器後不變
	generation string
	// problem 存了「啟用」但套用不起來的原因
	problem string
}

// LDAPSettingsView 畫面看到的 LDAP 設定(沒有密碼)
type LDAPSettingsView struct {
	Source   string   `json:"source"`
	Editable bool     `json:"editable"`
	EnvVars  []string `json:"envVars"`
	// Config 存的(或環境變數的)設定
	Config model.LDAPConfig `json:"config"`
	// HasBindPassword 有沒有存服務帳號密碼(密碼本身不會回傳)
	HasBindPassword bool `json:"hasBindPassword"`
	// CanStorePassword 有沒有設定 OMIXOR_SECRET_KEY(沒有就存不了服務帳號密碼)
	CanStorePassword bool `json:"canStorePassword"`
	// Active 目前有沒有開 LDAP 登入
	Active    bool        `json:"active"`
	Problem   string      `json:"problem"`
	Warnings  []string    `json:"warnings"`
	UpdatedAt *model.Time `json:"updatedAt"`
	// Reauth 呼叫者儲存前要怎麼重新確認本人(唯讀時沒有)
	Reauth *ReauthView `json:"reauth,omitempty"`
}

var (
	errLDAPNotManaged = &Error{Code: 404, Msg: "這台伺服器沒有提供 LDAP 設定"}
	errLDAPFromEnv    = &Error{Code: 409, Msg: "LDAP 設定由環境變數(OMIXOR_LDAP_URL 等)決定,網頁不能改;要改請調整部署設定後重開伺服器"}
	errWebAdminOnly   = &Error{Code: 403, Msg: "只有在網頁版登入的伺服器管理員能做"}
)

// needWebServerAdmin 瀏覽器 session 的伺服器管理員(宿主的 Admit 標 Browser 並保留角色);其他身分一律拒絕
func needWebServerAdmin(p *model.Principal) error {
	if p == nil || !p.Browser || p.Agent != nil || p.ReadOnly || p.Via == model.ViaOAuth || !p.ServerAdmin() {
		return errWebAdminOnly
	}
	return nil
}

// UseEnvLDAP 啟動時:LDAP 由環境變數決定(欄位已經由宿主套好),網頁唯讀
func (s *Service) UseEnvLDAP(env EnvLDAP) { s.ldapManage = ldapManagement{web: true, env: &env} }

// LoadStoredLDAP 啟動時:網頁可以設定 LDAP,套用存下的設定。要在 s.Secrets 設好之後呼叫。
// 任何問題都只記 log,不回錯誤(伺服器照常啟動,本機還救得回來)
func (s *Service) LoadStoredLDAP(logf func(string, ...any)) {
	s.ldapManage = ldapManagement{web: true}
	if s.Store == nil {
		return
	}
	row, err := s.storedLDAP()
	if err != nil {
		logf("警告:讀不到網頁存的 LDAP 設定,LDAP 登入沒有啟用:%v", err)
		s.ldapLive.Store(&ldapState{problem: "啟動時讀不到存下的設定,請重新儲存或重開伺服器"})
		return
	}
	st := s.stateFor(row)
	if row != nil {
		st.generation = ldapGeneration(*row)
	}
	s.ldapLive.Store(st)
	switch {
	case st.problem != "":
		logf("警告:網頁存的 LDAP 設定不能用,LDAP 登入沒有啟用:%s(用其他登入方式進網頁修正,或設 OMIXOR_LDAP_URL 改由環境變數決定)", st.problem)
	case st.set.Dir != nil:
		logf("LDAP 登入已啟用(網頁設定):%s,管理員 %d 人", row.Config.URL, len(st.set.Admins))
		for _, w := range ldapWarnings(row.Config) {
			logf("警告:%s", w)
		}
	}
}

// StoredLDAPManaged 網頁模式而且存過設定(宿主啟動時的其他檢查:存的設定有問題只警告)
func (s *Service) StoredLDAPManaged() bool {
	if !s.ldapManage.web || s.ldapManage.env != nil || s.Store == nil {
		return false
	}
	_, err := s.Store.GetServerLDAP()
	return !errors.Is(err, store.ErrNotFound)
}

// storedLDAP 存下的設定;沒存過回 (nil, nil)
func (s *Service) storedLDAP() (*model.ServerLDAP, error) {
	row, err := s.Store.GetServerLDAP()
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return row, err
}

// stateFor 存下的設定 → 生效狀態(沒存過、停用 = 沒有 LDAP;套不起來帶原因)
func (s *Service) stateFor(row *model.ServerLDAP) *ldapState {
	if row == nil || !row.Config.Enabled {
		return &ldapState{}
	}
	password, err := s.openLDAPPassword(row)
	if err == nil {
		var set LDAPSettings
		if set, err = s.buildLDAPSettings(row.Config, password); err == nil {
			return &ldapState{set: set}
		}
	}
	return &ldapState{problem: auditErrText(err)}
}

// ldapGeneration 存下的設定的指紋(不能反推內容)
func ldapGeneration(row model.ServerLDAP) string {
	b, _ := json.Marshal([]any{row.Config, row.Sealed, row.UpdatedAt.Unix()})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// ldapSecretContext 密文綁在連線目標上:網址、TLS 設定、服務帳號 DN 任一個不同就解不開,存的密碼送不到別的地方
func ldapSecretContext(c model.LDAPConfig) string {
	b, _ := json.Marshal([]any{c.URL, c.StartTLS, c.InsecureSkipVerify, c.CACert, c.BindDN})
	h := sha256.Sum256(b)
	return "server/ldap-bind/v1/" + hex.EncodeToString(h[:])
}

// openLDAPPassword 解開存的服務帳號密碼;直接 bind 的設定回空字串
func (s *Service) openLDAPPassword(row *model.ServerLDAP) (string, error) {
	if row.Config.BindDN == "" {
		return "", nil
	}
	if row.Sealed == "" {
		return "", fail(400, "沒有存服務帳號密碼")
	}
	if s.Secrets == nil {
		return "", fail(503, "沒有設定 OMIXOR_SECRET_KEY,解不開存的服務帳號密碼")
	}
	b, err := s.Secrets.OpenWith(row.Sealed, ldapSecretContext(row.Config))
	if err != nil {
		log.Printf("解不開存的 LDAP 服務帳號密碼:%v", err)
		return "", fail(400, "存的服務帳號密碼解不開(金鑰換了?),請重新輸入")
	}
	return string(b), nil
}

// ResealLDAPPassword 金鑰輪替:存的服務帳號密碼換成 box 的 active 金鑰。found = 有存密碼;changed = 這次有換
func ResealLDAPPassword(st store.Store, box secretbox.Box) (found, changed bool, err error) {
	row, err := st.GetServerLDAP()
	if errors.Is(err, store.ErrNotFound) {
		return false, false, nil
	}
	if err != nil || row.Sealed == "" {
		return false, false, err
	}
	out, changed, err := secretbox.ResealWith(box, row.Sealed, ldapSecretContext(row.Config))
	if err != nil || !changed {
		return true, false, err
	}
	changed, err = st.SwapServerLDAPSealed(row.Sealed, out)
	return true, changed, err
}

// ldapWarnings 不安全但允許的設定
func ldapWarnings(c model.LDAPConfig) []string {
	out := []string{}
	u, err := url.Parse(c.URL)
	if err == nil && strings.EqualFold(u.Scheme, "ldap") && !c.StartTLS {
		out = append(out, "LDAP 用明文連線(ldap:// 且沒開 StartTLS),使用者密碼會在網路上明碼傳送;建議改 ldaps:// 或開 StartTLS")
	}
	if c.InsecureSkipVerify {
		out = append(out, "不驗證 LDAP 伺服器的憑證,連線可能被攔截;只建議測試用")
	}
	return out
}

// LDAPAdminSettings 目前的 LDAP 設定(瀏覽器的伺服器管理員)
func (s *Service) LDAPAdminSettings(p *model.Principal) (*LDAPSettingsView, error) {
	if err := needWebServerAdmin(p); err != nil {
		return nil, err
	}
	if !s.ldapManage.web {
		return nil, errLDAPNotManaged
	}
	return s.ldapViewFor(p)
}

// ldapViewFor ldapView 加上呼叫者儲存前的確認方式
func (s *Service) ldapViewFor(p *model.Principal) (*LDAPSettingsView, error) {
	v, err := s.ldapView()
	if err == nil && v.Editable {
		v.Reauth = s.reauthView(p)
	}
	return v, err
}

func (s *Service) ldapView() (*LDAPSettingsView, error) {
	v := &LDAPSettingsView{Source: LDAPSourceNone, EnvVars: []string{}, CanStorePassword: s.Secrets != nil, Active: s.LDAPSettings().Dir != nil}
	if env := s.ldapManage.env; env != nil {
		v.Source, v.EnvVars, v.Config = LDAPSourceEnv, env.Vars, env.Config
	} else {
		v.Editable = true
		row, err := s.storedLDAP()
		if err != nil {
			return nil, err
		}
		if row != nil {
			v.Source, v.Config, v.HasBindPassword, v.UpdatedAt = LDAPSourceStored, row.Config, row.Sealed != "", &row.UpdatedAt
		}
		if st := s.ldapLive.Load(); st != nil {
			v.Problem = st.problem
		}
	}
	if v.Config.Admins == nil {
		v.Config.Admins = []string{}
	}
	v.Warnings = ldapWarnings(v.Config)
	return v, nil
}

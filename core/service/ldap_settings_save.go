package service

// ldap_settings_save.go 網頁設定 LDAP 的測試與儲存。防鎖死與防接管:
//   - 存「啟用」前要用送出的這份設定登入成功,而且那個帳號存了之後會是伺服器管理員
//   - 停用前要還有別的伺服器管理員登得進網頁(用 evoleap 登入過的)
//   - 網址、TLS 設定、服務帳號 DN 有一個變了,存的服務帳號密碼不能沿用(要重新輸入),不會被送到新的地方
//   - 停用只改開關,其他欄位照舊(不能先趁停用時換網址、之後沿用密碼)
//   - 儲存(含停用)前重新確認操作者本人(reauth.go),只看目前生效的設定;測試登入不用
//   - 測試登入和一般登入共用帳號失敗鎖定,另有自己的來源頻率限制;測試登入成功不清掉任何帳號的失敗次數;錯誤是固定句子,原文只進 log
//   - 存檔成功前後撤銷 LDAP 帳號的網頁 session(身分來源可能換了,要重新登入)

import (
	"errors"
	"log"
	"strings"

	"omixor-core/ldapauth"
	"omixor-core/model"
	"omixor-core/store"
)

// LDAPSettingsInput 儲存與測試的輸入。BindPassword 空 = 沿用存的(連線目標沒變才行);
// TestUsername、TestPassword 是拿來證明設定可用的帳密(不存、不記)
type LDAPSettingsInput struct {
	Config       model.LDAPConfig `json:"config"`
	BindPassword string           `json:"bindPassword"`
	TestUsername string           `json:"testUsername"`
	TestPassword string           `json:"testPassword"`
	// CurrentUsername、CurrentPassword 儲存時重新確認操作者本人(reauth.go;只送目前的目錄,不存、不記)
	CurrentUsername string `json:"currentUsername"`
	CurrentPassword string `json:"currentPassword"`
}

// LDAPTestResult 測試登入的結果
type LDAPTestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	// 以下只有 OK 才有
	Account string `json:"account,omitempty"`
	Name    string `json:"name,omitempty"`
	Email   string `json:"email,omitempty"`
	// Admin 存了之後這個帳號會不會是伺服器管理員
	Admin bool `json:"admin"`
}

// ldapSettingsCheckFailed 用網頁設定連線時各階段的固定句子
var ldapSettingsCheckFailed = map[string]string{
	ldapauth.StageCACert:      "CA 憑證無法使用",
	ldapauth.StageDial:        "連不到 LDAP 伺服器(位址、防火牆或 TLS 憑證)",
	ldapauth.StageStartTLS:    "StartTLS 失敗",
	ldapauth.StageServiceBind: "服務帳號 bind 失敗(檢查 DN 與密碼)",
	ldapauth.StageSearch:      "搜尋失敗(檢查搜尋起點、篩選與服務帳號權限)",
}

const msgLDAPCheckFailed = "連線失敗,詳細原因見伺服器紀錄"

// ldapEditable 能不能在網頁改
func (s *Service) ldapEditable(p *model.Principal) error {
	if err := needWebServerAdmin(p); err != nil {
		return err
	}
	if !s.ldapManage.web {
		return errLDAPNotManaged
	}
	if s.ldapManage.env != nil {
		return errLDAPFromEnv
	}
	return nil
}

// ldapPasswordFor 這份設定要用的服務帳號密碼:有給新的用新的;沒給時只有連線目標和存的完全相同才沿用
func (s *Service) ldapPasswordFor(c model.LDAPConfig, old *model.ServerLDAP, given string) (string, error) {
	switch {
	case c.BindDN == "":
		return "", nil
	case given != "":
		return given, nil
	case old == nil || old.Sealed == "":
		return "", fail(400, "要填服務帳號密碼")
	case ldapSecretContext(old.Config) != ldapSecretContext(c):
		return "", fail(400, "網址、TLS 設定或服務帳號 DN 改了,要重新輸入服務帳號密碼")
	}
	return s.openLDAPPassword(old)
}

// candidateLDAP 整理送出的設定、取得密碼、建立目錄(不存、不套用)
func (s *Service) candidateLDAP(in LDAPSettingsInput, old *model.ServerLDAP) (model.LDAPConfig, string, LDAPSettings, error) {
	c := normalizeLDAPConfig(in.Config)
	c.Enabled = true
	if err := validateLDAPConfig(c); err != nil {
		return c, "", LDAPSettings{}, err
	}
	password, err := s.ldapPasswordFor(c, old, in.BindPassword)
	if err != nil {
		return c, "", LDAPSettings{}, err
	}
	set, err := s.buildLDAPSettings(c, password)
	return c, password, set, err
}

// tryLDAPLogin 用候選設定登入一次。帳號失敗鎖定和一般登入共用;錯誤不用 401(那在網頁版代表 session 失效)
func (s *Service) tryLDAPLogin(set LDAPSettings, username, password, ip string) (*ldapauth.Identity, error) {
	set.Rate, set.probe = &s.logins.ldapSettings, true
	id, err := s.VerifyDirectory(set, username, password, ip)
	if err == nil {
		return id, nil
	}
	var de *DirectoryError
	if errors.As(err, &de) {
		log.Printf("LDAP 設定測試登入失敗:%v", de.Cause)
		msg := msgLDAPCheckFailed
		var se *ldapauth.StageError
		if errors.As(de.Cause, &se) && ldapSettingsCheckFailed[se.Stage] != "" {
			msg = ldapSettingsCheckFailed[se.Stage]
		}
		return nil, fail(502, "%s", msg)
	}
	var e *Error
	if errors.As(err, &e) && (e.Code == 401 || e.Code == 403) {
		return nil, fail(400, "%s", e.Msg)
	}
	return nil, err
}

// previewDirectoryAdmin 這個目錄身分依這份設定登入(不寫任何資料):能不能登入、登入後是不是伺服器管理員。規則同 resolveExternalUser
func (s *Service) previewDirectoryAdmin(set LDAPSettings, id *ldapauth.Identity) (bool, error) {
	x := set.externalIdentity(DirectoryIdentity{ID: id.ID, Email: id.Email, Name: id.Name}, set.isAdmin(id.ID))
	u, denied, err := s.matchExternalUser(x)
	switch {
	case err != nil:
		return false, err
	case denied != nil:
		return false, denied.err
	case u == nil:
		return x.admin, nil
	case u.Disabled:
		return false, fail(403, "這個帳號已停用")
	}
	return x.admin || u.Role == "admin", nil
}

// TestLDAPSettings 用送出的設定試登入(不存)。帳密或連線的問題在結果裡;設定本身不對、太頻繁是錯誤
func (s *Service) TestLDAPSettings(p *model.Principal, in LDAPSettingsInput, ip string) (*LDAPTestResult, error) {
	if err := s.ldapEditable(p); err != nil {
		return nil, err
	}
	old, err := s.storedLDAP()
	if err != nil {
		return nil, err
	}
	c, _, set, err := s.candidateLDAP(in, old)
	if err != nil {
		return nil, err
	}
	id, err := s.tryLDAPLogin(set, in.TestUsername, in.TestPassword, ip)
	var e *Error
	if err != nil && (!errors.As(err, &e) || e.Code == 429) {
		return nil, err
	}
	s.Audit(p, "auth.ldap.settings.test", "", map[string]any{"url": c.URL, "ok": err == nil})
	if err != nil {
		return &LDAPTestResult{Message: e.Msg}, nil
	}
	out := &LDAPTestResult{OK: true, Message: "登入成功", Account: id.ID, Name: id.Name, Email: directoryEmail(set.EmailDomain, id.ID, id.Email)}
	if out.Admin, err = s.previewDirectoryAdmin(set, id); err != nil {
		if !errors.As(err, &e) {
			return nil, err
		}
		return &LDAPTestResult{Message: "帳密正確,但依這份設定不能登入 omixor:" + e.Msg}, nil
	}
	return out, nil
}

// SaveLDAPSettings 儲存並立刻套用。Config.Enabled = false 只是停用(其他欄位不看)
func (s *Service) SaveLDAPSettings(p *model.Principal, in LDAPSettingsInput, ip string) (*LDAPSettingsView, error) {
	if err := s.ldapEditable(p); err != nil {
		return nil, err
	}
	s.ldapSaveMu.Lock()
	defer s.ldapSaveMu.Unlock()
	// 在鎖裡、讀任何輸入之前:確認用的是這次儲存前生效的設定
	reauth, err := s.reauthSelf(p, reauthProof{Username: in.CurrentUsername, Password: in.CurrentPassword}, ip)
	if err != nil {
		return nil, err
	}
	old, err := s.storedLDAP()
	if err != nil {
		return nil, err
	}
	var next model.ServerLDAP
	var state *ldapState
	passwordChanged := false
	if in.Config.Enabled {
		next, state, err = s.prepareEnabledLDAP(in, old, ip)
		passwordChanged = next.Config.BindDN != "" && in.BindPassword != ""
	} else {
		next, state, err = s.prepareDisabledLDAP(old)
	}
	if err != nil {
		return nil, err
	}
	next.UpdatedAt, next.SetBy = s.mt(), s.whoActor(p)
	if err := s.applyLDAP(next, state); err != nil {
		return nil, err
	}
	detail := ldapAuditDetail(next.Config, passwordChanged)
	detail["reauth"] = reauth
	s.Audit(p, "auth.ldap.settings.save", "", detail)
	log.Printf("LDAP 設定由 %s 在網頁儲存:啟用 %v,%s", p.User.Email, next.Config.Enabled, next.Config.URL)
	return s.ldapViewFor(p)
}

// prepareEnabledLDAP 檢查、試登入、確認有管理員、加密密碼
func (s *Service) prepareEnabledLDAP(in LDAPSettingsInput, old *model.ServerLDAP, ip string) (model.ServerLDAP, *ldapState, error) {
	var none model.ServerLDAP
	c, password, set, err := s.candidateLDAP(in, old)
	if err != nil {
		return none, nil, err
	}
	if c.BindDN != "" && s.Secrets == nil {
		return none, nil, fail(503, "要先設定 OMIXOR_SECRET_KEY 才能儲存服務帳號密碼")
	}
	if err := s.checkGitLabLink(set.Dir); err != nil {
		return none, nil, err
	}
	if strings.TrimSpace(in.TestUsername) == "" || in.TestPassword == "" {
		return none, nil, fail(400, "啟用 LDAP 要附一組能登入的伺服器管理員帳密(測試帳號)")
	}
	id, err := s.tryLDAPLogin(set, in.TestUsername, in.TestPassword, ip)
	if err != nil {
		return none, nil, prefixed("用測試帳號登入失敗,設定沒有存:", err)
	}
	admin, err := s.previewDirectoryAdmin(set, id)
	var e *Error
	if errors.As(err, &e) { // 輸入的問題,不回 403(那是呼叫者沒有權限)
		return none, nil, fail(400, "測試帳號依這份設定不能登入,設定沒有存:%s", e.Msg)
	}
	if err != nil {
		return none, nil, err
	}
	if !admin {
		return none, nil, fail(400, "測試帳號登入後不是伺服器管理員(把它加進管理員帳號名單),無法確認存了之後有人能管理,所以沒有存")
	}
	next := model.ServerLDAP{Config: c}
	if c.BindDN != "" {
		if next.Sealed, err = s.Secrets.SealWith([]byte(password), ldapSecretContext(c)); err != nil {
			return none, nil, err
		}
	}
	return next, &ldapState{set: set}, nil
}

// prepareDisabledLDAP 停用:只改開關
func (s *Service) prepareDisabledLDAP(old *model.ServerLDAP) (model.ServerLDAP, *ldapState, error) {
	if old == nil {
		return model.ServerLDAP{}, nil, fail(400, "還沒有存過 LDAP 設定")
	}
	ok, err := s.adminCanLoginWithoutLDAP()
	if err != nil {
		return model.ServerLDAP{}, nil, err
	}
	if !ok {
		return model.ServerLDAP{}, nil, fail(400, "停用之後沒有伺服器管理員能登入網頁版(要至少一位用 evoleap 登入過的伺服器管理員),所以沒有停用")
	}
	if err := s.checkGitLabLink(nil); err != nil {
		return model.ServerLDAP{}, nil, err
	}
	next := *old
	next.Config.Enabled = false
	return next, &ldapState{}, nil
}

// adminCanLoginWithoutLDAP 有 evoleap 登入,而且有沒停用、用 evoleap 登入過的伺服器管理員
func (s *Service) adminCanLoginWithoutLDAP() (bool, error) {
	if !s.OAuthEvoleapEnabled() {
		return false, nil
	}
	users, err := s.Store.ListUsers()
	if err != nil {
		return false, err
	}
	for _, u := range users {
		if u.Role == "admin" && !u.Disabled && u.EvoleapID != "" &&
			!strings.HasPrefix(u.EvoleapID, LDAPIDPrefix) && !strings.HasPrefix(u.EvoleapID, GitLabIDPrefix) {
			return true, nil
		}
	}
	return false, nil
}

// checkGitLabLink GitLab 併 LDAP 帳號開著時,目錄要能用服務帳號查(和啟動時的檢查一樣)
func (s *Service) checkGitLabLink(d Directory) error {
	if s.GitLab != nil && s.GitLab.LinkLDAP && !CanLookupDirectory(d) {
		return fail(400, "OMIXOR_GITLAB_LINK_LDAP 開著:LDAP 要保持啟用,而且用服務帳號搜尋")
	}
	return nil
}

// applyLDAP 撤銷 LDAP 的網頁 session → 存 → 套用 → 再撤銷一次(中間用舊設定登入的)。撤銷不了就不存
func (s *Service) applyLDAP(next model.ServerLDAP, state *ldapState) error {
	revoke := func() error {
		_, err := s.Store.RevokeTokensByDevicePrefix(WebDevicePrefix+LDAPIDPrefix, s.now())
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if err := revoke(); err != nil {
		log.Printf("存 LDAP 設定:撤銷 web session 失敗:%v", err)
		return fail(500, "暫時無法讓目前的 LDAP 登入失效,設定沒有存,請稍後再試")
	}
	if err := s.Store.SaveServerLDAP(next); err != nil {
		return err
	}
	state.generation = ldapGeneration(next)
	s.ldapLive.Store(state)
	if err := revoke(); err != nil {
		log.Printf("存 LDAP 設定後撤銷 web session 失敗:%v", err)
	}
	return nil
}

// ldapAuditDetail 稽核內容:沒有任何密碼
func ldapAuditDetail(c model.LDAPConfig, passwordChanged bool) map[string]any {
	return map[string]any{
		"enabled": c.Enabled, "url": c.URL, "startTLS": c.StartTLS, "insecureSkipVerify": c.InsecureSkipVerify, "customCA": c.CACert != "",
		"bindDN": c.BindDN, "baseDN": c.BaseDN, "userFilter": c.UserFilter, "userDNTemplate": c.UserDNTemplate, "requiredGroup": c.RequiredGroup,
		"admins": c.Admins, "emailDomain": c.EmailDomain, "trustMail": c.TrustMail, "passwordChanged": passwordChanged,
	}
}

// prefixed 在 *Error 的訊息前面加說明(狀態碼與 data 不變);其他錯誤原樣
func prefixed(prefix string, err error) error {
	var e *Error
	if errors.As(err, &e) {
		return &Error{Code: e.Code, Msg: prefix + e.Msg, Data: e.Data}
	}
	return err
}

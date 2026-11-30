package service

// reauth.go 敏感設定(目前:儲存 LDAP 登入設定,含停用)前重新確認操作者本人,偷到的 session 不能直接改誰登得進來。
// 做法依呼叫者帳號的登入方式:
//   - LDAP 帳號:重新輸入自己目前的密碼,向「目前生效」的目錄驗證(不是正要儲存的那份設定);
//     頻率限制與帳號失敗鎖定和網頁登入同一份,另外按使用者計一份(LDAP 設定的測試登入會清掉帳號那份,不能靠它擋猜密碼)
//   - evoleap 帳號:沒有可以在這裡驗證的密碼(evoleap 是瀏覽器核准登入),要求這個 session 是剛登入的(reauthLoginAge 內)
//   - 其他(認不出登入方式):一律拒絕
//
// 目錄不能用時 LDAP 帳號沒辦法確認:照救援方式處理(evoleap 的管理員,或在主機上設 OMIXOR_LDAP_URL)。
// 密碼不寫進任何紀錄、不儲存、不回傳;失敗不回 401(網頁版把 401 當成 session 失效)

import (
	"errors"
	"log"
	"strings"
	"time"

	"omixor-core/model"
)

// 重新確認的方式(ReauthView.Method)
const (
	ReauthPassword    = "password"    // 輸入目前的密碼
	ReauthRecentLogin = "recentLogin" // 要剛登入
	ReauthUnavailable = "unavailable" // 沒有辦法確認,不能做
)

// reauthLoginAge evoleap 帳號登入後多久內算「剛登入」
const reauthLoginAge = 10 * time.Minute

// ReauthView 畫面要怎麼讓呼叫者重新確認
type ReauthView struct {
	Method string `json:"method"`
	// Account password:目前登入的 LDAP 帳號
	Account string `json:"account,omitempty"`
	// Until recentLogin:這個 session 在這之前可以做;過了要重新登入
	Until *model.Time `json:"until,omitempty"`
}

// reauthProof 呼叫者重新輸入的帳密。Username 空 = 用帳號本身(目錄用別的欄位登入時才要填,例如 email)
type reauthProof struct{ Username, Password string }

var (
	errReauthUnavailable = &Error{Code: 409, Msg: "沒辦法確認你本人,不能改 LDAP 登入設定;請用 evoleap 登入的伺服器管理員操作,或在主機上設 OMIXOR_LDAP_URL 改由環境變數決定"}
	errReauthDirectory   = &Error{Code: 409, Msg: "目前的 LDAP 登入不能用,沒辦法確認你的密碼;請用 evoleap 登入的伺服器管理員操作,或在主機上設 OMIXOR_LDAP_URL 改由環境變數決定"}
	errReauthDirDown     = &Error{Code: 502, Msg: "連不上目前的 LDAP,沒辦法確認你的密碼,設定沒有存;目錄一直不能用時,請用 evoleap 登入的伺服器管理員操作,或在主機上設 OMIXOR_LDAP_URL"}
	errReauthStale       = &Error{Code: 409, Msg: "要剛登入才能改 LDAP 登入設定:請登出後重新用 evoleap 登入,10 分鐘內再儲存"}
	errReauthMissing     = &Error{Code: 400, Msg: "要輸入你目前的密碼,才能改 LDAP 登入設定"}
	errReauthWrong       = &Error{Code: 400, Msg: "目前密碼確認失敗(帳號或密碼錯誤,或不在允許的群組),設定沒有存"}
	errReauthOther       = &Error{Code: 400, Msg: "這組帳號密碼不是你目前登入的帳號,設定沒有存"}
)

// reauthMethod 這位呼叫者要用哪種方式確認(LDAP 帳號另回帳號)
func reauthMethod(p *model.Principal) (method, account string) {
	if account, ok := strings.CutPrefix(p.User.EvoleapID, LDAPIDPrefix); ok {
		return ReauthPassword, account
	}
	evoleap := p.User.EvoleapID != "" && !strings.HasPrefix(p.User.EvoleapID, GitLabIDPrefix)
	webSession := p.Token.Web && !strings.HasPrefix(p.Token.Device, WebDevicePrefix+LDAPIDPrefix)
	if evoleap && webSession {
		return ReauthRecentLogin, ""
	}
	return ReauthUnavailable, ""
}

// reauthView 給畫面的說明
func (s *Service) reauthView(p *model.Principal) *ReauthView {
	method, account := reauthMethod(p)
	v := &ReauthView{Method: method, Account: account}
	switch method {
	case ReauthPassword:
		if s.LDAPSettings().Dir == nil {
			v.Method = ReauthUnavailable
		}
	case ReauthRecentLogin:
		v.Until = &model.Time{Time: p.Token.CreatedAt.Add(reauthLoginAge)}
	}
	return v
}

// reauthSelf 重新確認呼叫者本人,回傳用的方式(寫進稽核)
func (s *Service) reauthSelf(p *model.Principal, proof reauthProof, ip string) (string, error) {
	method, account := reauthMethod(p)
	switch method {
	case ReauthRecentLogin:
		if p.Token.CreatedAt.IsZero() || !s.now().Before(p.Token.CreatedAt.Add(reauthLoginAge)) {
			return method, errReauthStale
		}
		return method, nil
	case ReauthPassword:
		return method, s.reauthDirectory(p.User.ID, account, proof, ip)
	}
	return method, errReauthUnavailable
}

// reauthDirectory 向目前生效的目錄驗證 account 本人的密碼
func (s *Service) reauthDirectory(userID, account string, proof reauthProof, ip string) error {
	set := s.LDAPSettings()
	if set.Dir == nil {
		return errReauthDirectory
	}
	if proof.Password == "" {
		return errReauthMissing
	}
	if wait, ok := s.reauthFails.reserve(userID, s.now(), s.LDAPMaxFailures, s.LDAPFailWindow); !ok {
		return &Error{Code: 429, Msg: "確認密碼連續失敗太多次,請稍後再試", Data: map[string]any{"retryAfter": max1(int(wait.Seconds()))}}
	}
	username := strings.TrimSpace(proof.Username)
	if username == "" {
		username = account
	}
	set.Rate = &s.logins.webLDAP
	id, err := s.VerifyDirectory(set, username, proof.Password, ip)
	if err != nil {
		return s.reauthFailure(userID, err)
	}
	if !strings.EqualFold(id.ID, account) { // 別人的帳密:算一次失敗
		return errReauthOther
	}
	s.reauthFails.Succeeded(userID)
	return nil
}

// reauthFailure 目錄驗證的錯誤 → 給畫面的錯誤。沒有真的驗到密碼的(太頻繁、目錄故障)不算失敗
func (s *Service) reauthFailure(userID string, err error) error {
	var de *DirectoryError
	if errors.As(err, &de) {
		s.reauthFails.Abort(userID)
		log.Printf("LDAP 重新確認密碼失敗:%v", de.Cause)
		return errReauthDirDown
	}
	switch Code(err) {
	case 400, 401, 403:
		return errReauthWrong
	}
	s.reauthFails.Abort(userID)
	return err
}

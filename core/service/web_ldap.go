package service

// web_ldap.go 瀏覽器畫面(omixor server 的 /console)用 LDAP 帳號密碼登入,換一個 web session(websession.go)。
// 身分規則和 POST /api/auth/ldap 完全相同(ProveLDAP:帳號失敗鎖定、管理員名單、第一次登入建成一般使用者、停用不能登入),
// 差別只在發的是會到期的 web session。
//
// 限額和 evoleap 網頁登入同一種(LoginRate:密碼正確退回名額、全部上限保留一部分給沒打錯過的來源),和 REST、OAuth 同意頁分開計;
// 帳號失敗鎖定仍然是同一份,所以多一個入口不會讓同一個帳號能多猜幾次。
//
// 驗證期間 LDAP 設定被改掉(換目錄、停用)的登入不發 session(見 issueUnderLDAP;REST 的 token 登入同一套)。
// OAuth 同意頁用設定的世代(LDAPSnapshot)擋同一件事。
// 網頁 session 之後的目錄重新確認見 web_recheck.go。

import (
	"log"
	"time"
)

// ErrLDAPChanged 驗證途中 LDAP 設定改了(REST、網頁、OAuth 同意頁同一句)
var ErrLDAPChanged = &Error{Code: 409, Msg: "登入途中 LDAP 設定改了,請重新登入"}

// LoginWebWithLDAP 驗證帳號密碼並發 web session(有效 ttl)
func (s *Service) LoginWebWithLDAP(username, password, ip string, ttl time.Duration) (*LoginResult, error) {
	set, version := s.ldapSnapshot()
	set.Rate = &s.logins.webLDAP
	u, err := s.ProveLDAP(set, username, password, ip)
	if err != nil {
		return nil, err
	}
	// 裝置名稱記身分鍵(ldap:<帳號>):之後的請求靠它知道這個 session 要向目錄重新確認
	res, err := s.issueUnderLDAP(version, func() (*LoginResult, error) { return s.IssueWebSession(u.ID, u.EvoleapID, ttl) })
	if err != nil {
		return nil, err
	}
	s.webChecked.mark(res.TokenID, s.now()) // 剛驗過密碼
	return res, nil
}

// issueUnderLDAP 發 token 或 session 後再看一次設定是不是驗證時那一版,不是就撤銷。
// 順序要緊:applyLDAP 是先換版本再撤銷 web session,所以這裡「先發再看」不會有漏網的
func (s *Service) issueUnderLDAP(version *ldapState, issue func() (*LoginResult, error)) (*LoginResult, error) {
	res, err := issue()
	if err != nil {
		return nil, err
	}
	if s.ldapLive.Load() != version {
		if err := s.Store.RevokeToken(res.TokenID, s.now()); err != nil {
			log.Printf("LDAP 設定改了,撤銷剛發的 token 失敗:%v", err)
		}
		return nil, ErrLDAPChanged
	}
	return res, nil
}

package service

// web_recheck.go LDAP 網頁登入的 session 向目錄重新確認(規則同 OAuth 的 refresh,見 oauth_ldap.go):
//   - 能用服務帳號查:每 webRecheckEvery 確認一次。確定不能登入(不存在、停用、不在群組)→ 撤銷這個 session(401);
//     目錄故障或設定問題 → 這次回 503,不撤銷(稍後可以再試)
//   - 查不了(只用 DN 範本 bind):session 最長用 uncheckedAge(預設 12 小時),到期要重新輸入密碼
//   - LDAP 登入已經停用(重開時拿掉設定):不能再用
//
// 「上次確認的時間」只記在記憶體;重開伺服器後下一個請求就會重新確認

import (
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"omixor-core/model"
	"omixor-core/store"
)

// webRecheckEvery 和 OAuth access token 的有效時間一樣:目錄那邊停用,最晚約這麼久生效
const webRecheckEvery = 10 * time.Minute

// webRecheckMax 記錄超過這麼多筆時清掉過期的
const webRecheckMax = 10000

var (
	errWebDirectoryGone    = &Error{Code: 401, Msg: "這個 LDAP 帳號已經不能登入,請重新登入"}
	errWebDirectoryUnknown = &Error{Code: 503, Msg: "現在無法向 LDAP 確認這個帳號,請稍後再試"}
)

// webRechecks token id → 上次向目錄確認通過的時間。零值可用
type webRechecks struct {
	mu sync.Mutex
	at map[string]time.Time
}

func (c *webRechecks) fresh(id string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, ok := c.at[id]
	return ok && now.Sub(at) < webRecheckEvery
}

func (c *webRechecks) mark(id string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at == nil {
		c.at = map[string]time.Time{}
	}
	if len(c.at) >= webRecheckMax {
		for k, at := range c.at {
			if now.Sub(at) >= webRecheckEvery {
				delete(c.at, k)
			}
		}
	}
	c.at[id] = now
}

// recheckWebSession 不是 LDAP 登入發的 session 一律放行
func (s *Service) recheckWebSession(p *model.Principal) error {
	if !strings.HasPrefix(p.Token.Device, WebDevicePrefix+LDAPIDPrefix) {
		return nil
	}
	account, isLDAP := strings.CutPrefix(p.User.EvoleapID, LDAPIDPrefix)
	set, on := s.currentLDAP()
	if !isLDAP || !on {
		return errWebDirectoryGone
	}
	now := s.now()
	r, can := rechecker(set)
	if !can {
		if !now.Before(p.Token.CreatedAt.Add(uncheckedAge(set))) {
			return errWebDirectoryGone
		}
		return nil
	}
	if s.webChecked.fresh(p.Token.ID, now) {
		return nil
	}
	_, err := r.Recheck(account)
	if err == nil {
		s.webChecked.mark(p.Token.ID, now)
		return nil
	}
	reason := directoryGone(err)
	if reason == "" {
		log.Printf("網頁 session:向 LDAP 確認帳號 %s 失敗:%v", account, err)
		return errWebDirectoryUnknown
	}
	if err := s.Store.RevokeToken(p.Token.ID, now); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	s.Audit(p, "token.revoke", "", map[string]any{"token": p.Token.ID, "via": "ldap", "username": account, "reason": reason})
	return errWebDirectoryGone
}

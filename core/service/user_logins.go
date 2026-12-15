package service

// user_logins.go 帳號停用時撤銷這個人既有的登入:omixor token(CLI、App、瀏覽器的 web session、未用的手機配對碼)、OAuth 授權,
// 以及他領取任務時簽出的角色憑證(任務退回待領取;憑證在他手上,不撤銷的話停用後還能用角色身分讀寫)。
// 停用時撤銷;從停用改回啟用之前再撤銷一次(停用期間的撤銷沒做完、或舊版停用的帳號),重新啟用不會讓舊的登入復活。

import (
	"errors"

	"omixor-core/model"
	"omixor-core/store"
)

func (s *Service) revokeUserLogins(p *model.Principal, u *model.User) error {
	now := s.now()
	tokens, err := s.Store.RevokeUserTokens(u.ID, now)
	if err != nil {
		return err
	}
	if tokens > 0 {
		s.Audit(p, "token.revoke", "", map[string]any{"email": u.Email, "reason": "disabled", "count": tokens})
	}
	grants, err := s.oauthStore().RevokeOAuthUser(u.ID, now)
	if err != nil {
		return err
	}
	if grants > 0 {
		s.Audit(p, "oauth.revoked", "", map[string]any{"email": u.Email, "reason": "disabled", "count": grants})
	}
	s.agents.mu.Lock()
	defer s.agents.mu.Unlock()
	orgs, err := s.Store.ListOrgs()
	if err != nil {
		return err
	}
	for _, o := range orgs { // 所有組織:伺服器管理員不用是成員也能領
		if err := s.releaseTasksClaimedBy(p, u, o.ID, disabledRelease); err != nil {
			return err
		}
	}
	return nil
}

// releaseReason 代別人退回任務的原因:任務備註的文字與操作紀錄的 reason
type releaseReason struct{ note, audit string }

var (
	disabledRelease      = releaseReason{"領取者的帳號已停用,角色憑證作廢,任務退回待領取", "disabled"}
	removedMemberRelease = releaseReason{"領取者已移出組織,角色憑證作廢,任務退回待領取", "member_removed"}
)

// releaseTasksClaimedBy 這個人在一個組織裡領取、進行中的任務退回待領取,角色憑證一併作廢。呼叫端要拿著 agents.mu
func (s *Service) releaseTasksClaimedBy(p *model.Principal, u *model.User, org string, why releaseReason) error {
	if u.ActorID == "" { // 沒有 actor 的帳號沒領過任務(領取者記的是 actor id)
		return nil
	}
	tasks, err := s.Store.ListAgentTasks(org)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if t.Status != "inProgress" || t.ClaimedBy != u.ActorID {
			continue
		}
		if _, err := s.releaseWithSystemNote(org, t, why.note); err != nil {
			return err
		}
		s.Audit(p, "agent.task.release", org, map[string]any{"task": t.ID, "agent": t.AgentID, "reason": why.audit})
	}
	return nil
}

// userDisabled 這個 actor 是不是已停用的使用者(不是使用者的 actor:角色、系統、本機身分,不算停用)
func (s *Service) userDisabled(actorID string) (bool, error) {
	if actorID == "" {
		return false, nil
	}
	u, err := s.Store.UserByActorID(actorID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return u.Disabled, nil
}

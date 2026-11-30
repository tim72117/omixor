package orgcreds

import (
	"context"
	"errors"
	"sync"
	"time"

	"omixor-core/model"
	"omixor-core/secretbox"
	"omixor-core/store"
)

// 伺服器自己取得的憑證(瀏覽器授權換到的權杖):存入、輪替(更新權杖)、撤銷。
// 這種 method 不列在 Kind.Methods,所以通用的設定路由收不進來,只能由模組在做完授權流程後呼叫 StoreIssued。
//
// 鎖的順序:LockToken(組織 + 種類)→ lock()(orgcreds 全部寫入)。更新權杖時先拿 LockToken,
// 設定與刪除也拿,所以「正在換新權杖」和「換掉或刪掉憑證」不會交錯。

// ReauthRequired 授權失效時寫進 checkError 的固定句子;CredentialView.NeedsReauth 以它判斷
const ReauthRequired = "reauthorization required: the authorization expired or was revoked; an organization admin must authorize again in the web UI"

// MethodOAuth 瀏覽器授權取得的憑證
const MethodOAuth = "oauth"

const revokeTimeout = 10 * time.Second

var tokenLocks sync.Map // "org|kind" → *sync.Mutex

// LockToken 同一個組織、同一種憑證的「換新權杖、設定、刪除」互斥(單一程式內;server 只支援單一實例)
func LockToken(org, kind string) (unlock func()) {
	v, _ := tokenLocks.LoadOrStore(org+"|"+kind, &sync.Mutex{})
	m := v.(*sync.Mutex)
	m.Lock()
	return m.Unlock
}

// Issued 伺服器取得的憑證。Secret 是要加密存放的明文;Account、Scopes 是授權的帳號與範圍(不是機密)
type Issued struct {
	Method  string
	Secret  string
	Account string
	Scopes  []string
}

// StoreIssued 存一份伺服器取得的憑證(整份取代;組織管理員),舊的依 Kind.Revoke 撤銷。呼叫端要先驗證過
func (s *Service) StoreIssued(ctx context.Context, p *model.Principal, org, kind string, in Issued) (*CredentialView, error) {
	k, err := s.requireWrite(p, org, kind)
	if err != nil {
		return nil, err
	}
	return s.put(ctx, p, org, k, parsedCred{method: in.Method, secret: in.Secret}, Identity{Account: in.Account, Scopes: in.Scopes})
}

// Rotate 把已存憑證的明文從 expect 換成 next(更新權杖),checkError 是換完之後的狀態(空 = 正常)。
// 目前的明文已經不是 expect(被換掉或刪掉)回 false。呼叫端要拿著 LockToken
func (s *Service) Rotate(org, kind, expect, next, checkError string) (bool, error) {
	box := s.Svc.Secrets
	if box == nil {
		return false, ErrNoKey
	}
	sealed, err := box.SealWith([]byte(next), secretContext(org, kind))
	if err != nil {
		return false, errors.New("cannot encrypt the credential")
	}
	defer s.lock()()
	for range 3 { // 另一個程式在重新加密(secrets reseal)時密文會變、明文不變:重讀再換
		row, err := s.Svc.Store.GetOrgSecret(org, kind)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		plain, err := box.OpenWith(row.Sealed, secretContext(org, kind))
		if err != nil || string(plain) != expect {
			return false, err
		}
		ok, err := s.Svc.Store.SwapOrgSecretSealed(org, kind, row.Sealed, sealed, secretbox.SealedKeyID(sealed))
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		if row.CheckError == checkError {
			return true, nil
		}
		now := s.Svc.NowTime()
		row.Sealed, row.KeyID, row.CheckError, row.CheckedAt = sealed, secretbox.SealedKeyID(sealed), checkError, &now
		return true, s.Svc.Store.SaveOrgSecret(*row)
	}
	return false, errors.New("the stored credential keeps changing")
}

// previous 要被換掉或刪掉的舊憑證(只有需要撤銷的種類才讀;讀不到就不撤銷)
func (s *Service) previous(ctx context.Context, org string, k Kind) (Cred, bool) {
	if k.Revoke == nil {
		return Cred{}, false
	}
	c, err := s.source().Token(ctx, org, k.ID)
	return c, err == nil
}

// revoke 撤銷舊憑證(盡力而為:失敗不影響刪除或取代)。回傳要寫進稽核的欄位
func (s *Service) revoke(ctx context.Context, org string, k Kind, old Cred, next *Cred, detail map[string]any) {
	s.revokeWith(ctx, VerifyEnv{Org: org, Svc: s.Svc, Doer: s.Doer}, k, old, next, detail)
}

func (s *Service) revokeWith(ctx context.Context, env VerifyEnv, k Kind, old Cred, next *Cred, detail map[string]any) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
	defer cancel()
	attempted, err := k.Revoke(ctx, env, old, next)
	if attempted {
		detail["revoked"] = err == nil
	}
}

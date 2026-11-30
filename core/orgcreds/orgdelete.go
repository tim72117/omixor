package orgcreds

import (
	"context"

	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/store"
)

// 刪組織時,組織的憑證列跟著刪掉;有瀏覽器授權的要和刪除單一憑證一樣向平台撤銷(盡力而為,Kind.Revoke)。
// 刪除前先把憑證讀出來(撤銷要用的應用程式憑證也在裡面),刪成功才撤銷:組織的列已經不在,
// 「別的組織還在用同一個授權就不撤銷」看到的是刪除後的狀態。

func init() { service.OnOrgDelete(revokeOnOrgDelete) }

// snapshot 刪除前讀出來的同一個組織的憑證
type snapshot map[string]Cred

func (s snapshot) Token(_ context.Context, _, kind string) (Cred, error) {
	if c, ok := s[kind]; ok {
		return c, nil
	}
	return Cred{}, ErrNoCredential
}

func revokeOnOrgDelete(svc *service.Service, p *model.Principal, org string) func(deleted bool) {
	s := New(svc)
	ctx := context.Background() // 撤銷不跟著請求取消
	var unlocks []func()
	var revocable []Kind
	for _, k := range Kinds() {
		if k.Revoke != nil { // 刪除完成前不能換新權杖(固定用登記順序拿鎖)
			unlocks = append(unlocks, LockToken(org, k.ID))
			revocable = append(revocable, k)
		}
	}
	creds := snapshot{}
	// 讀不到清單或解不開的憑證就不撤銷,不擋刪除
	metas, _ := svc.Store.ListOrgSecretMeta(org)
	for _, m := range metas {
		if !store.ValidSecretKind(m.Kind) {
			continue
		}
		if c, err := s.source().Token(ctx, org, m.Kind); err == nil {
			creds[m.Kind] = c
		}
	}
	return func(deleted bool) {
		for _, u := range unlocks {
			u()
		}
		if !deleted {
			return
		}
		for _, k := range revocable {
			old, ok := creds[k.ID]
			if !ok {
				continue
			}
			detail := map[string]any{"kind": k.ID, "reason": "org.delete"}
			s.revokeWith(ctx, VerifyEnv{Org: org, Svc: svc, Doer: s.Doer, Creds: creds}, k, old, nil, detail)
			if _, attempted := detail["revoked"]; attempted {
				svc.Audit(p, "integration.credential.delete", org, detail)
			}
		}
	}
}

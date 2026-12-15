package service_test

import (
	"testing"

	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/store"
	"omixor-core/storetest"
)

// claimedByAlice alice 領一筆新任務;回任務 id 與角色憑證的密鑰
func claimedByAlice(t *testing.T, st store.Store) (svc *service.Service, root, alice, bob *model.Principal, task, secret string) {
	t.Helper()
	svc, root, boss, alice, bob := issueEnv(t, st)
	tk, err := svc.AssignTask(boss, "o1", service.TaskInput{AgentID: "dev", Title: "停用測試"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.ClaimTask(alice, "o1", service.ClaimInput{AgentID: "dev", TaskID: tk.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AuthenticateAgent("dev", res.Credential.Secret, "ip"); err != nil {
		t.Fatalf("停用前憑證要能用:%v", err)
	}
	return svc, root, alice, bob, tk.ID, res.Credential.Secret
}

func TestDisableUserRevokesAgentCredentials(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, root, _, _, task, secret := claimedByAlice(t, st)
		if err := svc.SetUserDisabled(root, "alice@x", true); err != nil {
			t.Fatal(err)
		}
		_, err := svc.AuthenticateAgent("dev", secret, "ip")
		wantCode(t, "停用後角色憑證", err, 401)
		if got := taskOf(t, st, task); got.Status != "queued" || got.ClaimedBy != "" || got.LockedUntil != nil {
			t.Fatalf("任務要退回待領取:%+v", got)
		}
		if err := svc.SetUserDisabled(root, "alice@x", false); err != nil {
			t.Fatal(err)
		}
		_, err = svc.AuthenticateAgent("dev", secret, "ip")
		wantCode(t, "重新啟用後舊憑證不復活", err, 401)
	})
}

// 只撤銷被停用的人領的任務
func TestDisableOtherUserKeepsAgentCredentials(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, root, _, _, task, secret := claimedByAlice(t, st)
		if err := svc.SetUserDisabled(root, "bob@x", true); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.AuthenticateAgent("dev", secret, "ip"); err != nil {
			t.Fatalf("別人的憑證不受影響:%v", err)
		}
		if got := taskOf(t, st, task); got.Status != "inProgress" {
			t.Fatalf("別人的任務不受影響:%+v", got)
		}
	})
}

// 帳號已停用但憑證還在(撤銷沒做完):驗證時也要擋
func TestAgentCredentialOfDisabledClaimantDenied(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, _, _, _, _, secret := claimedByAlice(t, st)
		u, err := st.UserByActorID(storetest.User(t, st, "alice@x").ID)
		if err != nil {
			t.Fatal(err)
		}
		u.Disabled = true
		if err := st.SaveUser(*u); err != nil { // 直接寫 store:跳過 SaveUser 的撤銷
			t.Fatal(err)
		}
		_, err = svc.AuthenticateAgent("dev", secret, "ip")
		wantCode(t, "領取者已停用", err, 401)
	})
}

// 移出組織:他在這個組織領的任務退回待領取、角色憑證作廢;不是成員的人(伺服器管理員也能領)回 404、什麼都不動
func TestRemoveMemberRevokesAgentCredentials(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, root, _, _, task, secret := claimedByAlice(t, st)
		wantCode(t, "不是成員", svc.RemoveMember(root, "o1", root.User.Email), 404)
		if _, err := svc.AuthenticateAgent("dev", secret, "ip"); err != nil {
			t.Fatalf("移除別人(非成員)不影響憑證:%v", err)
		}
		if err := svc.RemoveMember(root, "o1", "alice@x"); err != nil {
			t.Fatal(err)
		}
		_, err := svc.AuthenticateAgent("dev", secret, "ip")
		wantCode(t, "移出後角色憑證", err, 401)
		if got := taskOf(t, st, task); got.Status != "queued" || got.ClaimedBy != "" || got.LockedUntil != nil {
			t.Fatalf("任務要退回待領取:%+v", got)
		}
	})
}

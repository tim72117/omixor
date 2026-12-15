package service_test

import (
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// 角色子項的租約:子項、綁定任務、角色憑證一起續約;同一人再領取消舊任務。

// roleItem 固定可調的時鐘下,alice 領一個指派給角色的子項;advance 把時鐘往後撥
func roleItem(t *testing.T) (e *rEnv, r *service.ItemClaimResult, advance func(time.Duration)) {
	t.Helper()
	e = newREnv(t)
	now := time.Now().UTC().Truncate(time.Second)
	e.svc.Now = func() time.Time { return now }
	it := addItem(t, e, e.boss, e.appIssue.ID, service.ItemInput{Title: "交給研發長", Assignee: "agent:cto"})
	r, err := e.svc.ClaimItem(e.alice, "o1", e.appIssue.ID, it.Key, service.ItemClaimInput{})
	if err != nil {
		t.Fatal(err)
	}
	return e, r, func(d time.Duration) { now = now.Add(d) }
}

// leases 子項與任務目前的到期時間(要一致)
func leases(t *testing.T, e *rEnv, r *service.ItemClaimResult) time.Time {
	t.Helper()
	it, err := e.svc.GetItem(e.boss, "o1", e.appIssue.ID, r.Item.Key)
	if err != nil || it.LockedUntil == nil {
		t.Fatalf("子項:%+v %v", it, err)
	}
	tk, err := e.svc.GetAgentTask(e.boss, "o1", r.Task.ID)
	if err != nil || tk.LockedUntil == nil {
		t.Fatalf("任務:%+v %v", tk, err)
	}
	if !it.LockedUntil.Equal(tk.LockedUntil.Time) {
		t.Fatalf("子項與任務的到期時間要一致:%v / %v", it.LockedUntil.Time, tk.LockedUntil.Time)
	}
	return it.LockedUntil.Time
}

// reporters 兩條續約路徑
var reporters = map[string]func(e *rEnv, p *model.Principal, r *service.ItemClaimResult) error{
	"issue_item_report": func(e *rEnv, p *model.Principal, r *service.ItemClaimResult) error {
		_, err := e.svc.ReportItem(p, "o1", e.appIssue.ID, r.Item.Key, service.ItemReport{Status: "doing"})
		return err
	},
	"agent_task_report": func(e *rEnv, p *model.Principal, r *service.ItemClaimResult) error {
		st := "inProgress"
		_, err := e.svc.ReportTask(p, "o1", r.Task.ID, service.TaskReport{Status: &st})
		return err
	},
}

func TestRoleItemReportRenewsItemTaskAndCredential(t *testing.T) {
	for name, report := range reporters {
		for _, asAgent := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				e, r, advance := roleItem(t)
				first := leases(t, e, r)
				p := e.alice
				if asAgent {
					var err error
					if p, err = e.svc.AuthenticateAgent("cto", r.Credential.Secret, "ip"); err != nil {
						t.Fatal(err)
					}
				}
				advance(90 * time.Minute)
				if err := report(e, p, r); err != nil {
					t.Fatal(err)
				}
				if got := leases(t, e, r); got.Sub(first) != 90*time.Minute {
					t.Fatalf("要延長 90 分鐘:%v → %v", first, got)
				}
				advance(time.Hour) // 超過原本的憑證期限
				if _, err := e.svc.AuthenticateAgent("cto", r.Credential.Secret, "ip"); err != nil {
					t.Fatalf("憑證要跟著延長:%v", err)
				}
				// 一直續約也不超過領取起算的 MaxLeaseTotal
				for range 8 {
					if err := report(e, p, r); err != nil {
						t.Fatal(err)
					}
					advance(time.Hour)
				}
				claimed := first.Add(-service.DefaultAgentCredTTL)
				if got := leases(t, e, r); !got.Equal(claimed.Add(service.MaxLeaseTotal)) {
					t.Fatalf("上限:%v,要 %v", got, claimed.Add(service.MaxLeaseTotal))
				}
			})
		}
	}
}

func TestRoleItemReportByNonClaimantKeepsLease(t *testing.T) {
	for name, report := range reporters {
		t.Run(name, func(t *testing.T) {
			e, r, advance := roleItem(t)
			first := leases(t, e, r)
			advance(time.Hour)
			if err := report(e, e.boss, r); err != nil { // 組織管理員可以回報,但不替領取者續約
				t.Fatal(err)
			}
			if got := leases(t, e, r); !got.Equal(first) {
				t.Fatalf("非領取者不能延長:%v → %v", first, got)
			}
		})
	}
}

func TestRoleItemReclaimCancelsPreviousTask(t *testing.T) {
	e, r, _ := roleItem(t)
	r2, err := e.svc.ClaimItem(e.alice, "o1", e.appIssue.ID, r.Item.Key, service.ItemClaimInput{})
	if err != nil || r2.Task == nil || r2.Task.ID == r.Task.ID {
		t.Fatalf("再領:%+v %v", r2, err)
	}
	if old, _ := e.svc.GetAgentTask(e.boss, "o1", r.Task.ID); old.Status != "canceled" {
		t.Fatalf("舊任務要取消:%+v", old)
	}
	if _, err := e.svc.AuthenticateAgent("cto", r.Credential.Secret, "ip"); err == nil {
		t.Fatal("舊憑證要作廢")
	}
	it, _ := e.svc.GetItem(e.boss, "o1", e.appIssue.ID, r.Item.Key)
	if it.Status != model.ItemDoing || it.TaskID != r2.Task.ID || it.ClaimedBy != "alice@x" {
		t.Fatalf("子項要維持進行中並綁新任務:%+v", it)
	}
}

// 別人直接領了子項上次的任務(子項還是待領取)時,換人領子項要 409,對方進行中的任務不動
func TestRoleItemClaimKeepsTaskHeldByOther(t *testing.T) {
	e, r, _ := roleItem(t)
	if _, err := e.svc.ReleaseTask(e.alice, "o1", r.Task.ID, ""); err != nil { // 任務退回待領取,子項回 todo、仍記著任務
		t.Fatal(err)
	}
	if _, err := e.svc.ClaimTask(e.bob, "o1", service.ClaimInput{AgentID: "cto", TaskID: r.Task.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ClaimItem(e.carol, "o1", e.appIssue.ID, r.Item.Key, service.ItemClaimInput{}); code(err) != 409 {
		t.Fatalf("要 409:%v", err)
	}
	if tk, _ := e.svc.GetAgentTask(e.boss, "o1", r.Task.ID); tk.Status != "inProgress" || tk.ClaimedBy != "bob@x" {
		t.Fatalf("對方的任務不能動:%+v", tk)
	}
	if it, _ := e.svc.GetItem(e.boss, "o1", e.appIssue.ID, r.Item.Key); it.ClaimedBy != "" || it.Status != model.ItemTodo {
		t.Fatalf("子項領取要放掉:%+v", it)
	}
}

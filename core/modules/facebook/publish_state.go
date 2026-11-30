package facebook

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"omixor-core/egress"
	"omixor-core/model"
	"omixor-core/redact"
	"omixor-core/service"
)

// 發佈中與結果不明:
//
//	draft → publishing(送出前,claimPublish)→ published / scheduled(成功)
//	                                        → draft(Facebook 明確拒絕,或還沒送出就失敗)
//	                                        → unconfirmed(不知道 Facebook 收到沒有)
//	unconfirmed → published / scheduled(人確認專頁上有這則;排程時間還沒到的是 scheduled)或 draft(人確認沒有,可以重發),見 Resolve
//	scheduled 但沒有貼文 id(人工確認出來的,取消排程對不到它)→ draft(已經取消或沒有)或 published(時間到了、發出去了),同樣用 Resolve
//
// publishing 超過 publishLease 還沒有結果(行程中途結束、結果寫不進資料庫)視為 unconfirmed:寧可要人確認,不要自動重發。

const (
	statePublishing  = "publishing"
	stateUnconfirmed = "unconfirmed"

	outcomePublished = "published"
	outcomeRetry     = "retry"

	// publishLease 要遠大於 post 的時限(2*upstreamLimit)
	publishLease = 10 * upstreamLimit
)

// stateAt 資料庫裡的狀態在 now 這個時間點代表什麼
func (d Draft) stateAt(now time.Time) string {
	if d.State == statePublishing && now.Sub(d.UpdatedAt.Time) > publishLease {
		return stateUnconfirmed
	}
	return d.State
}

// unknownOutcome 送出了貼文,但不知道 Facebook 有沒有收下
type unknownOutcome struct{ cause error }

func (e *unknownOutcome) Error() string { return e.cause.Error() }
func (e *unknownOutcome) Unwrap() error { return e.cause }

// rejected 確定沒有發出去:Graph 明確拒絕,或請求根本沒送到。其他一律當作不知道
func rejected(err error) bool {
	if ge, ok := asGraph(err); ok {
		// code 1、2 是 Graph 的「未知錯誤」「服務暫時無法使用」,和 5xx、408 一樣可能已經處理了一半
		return ge.Status < http.StatusInternalServerError && ge.Status != http.StatusRequestTimeout && ge.Code != 1 && ge.Code != 2
	}
	return errors.Is(err, egress.ErrBlockedAddress) || errors.Is(err, egress.ErrInsecureScheme) || errors.Is(err, egress.ErrUpstreamTLS)
}

// claimPublish 把草稿改成 publishing;讀了之後有人改過或先佔走就 409
// when 是這次排程到何時(nil = 立刻發佈),結果不明時 Resolve 要用
func (a *app) claimPublish(ctx context.Context, st draftStore, org string, d Draft, when *time.Time) error {
	n, err := st.db.Exec(ctx, `update omixor_facebook_drafts set state = 'publishing', error = '', publish_at = $5, updated_at = $3, version = version + 1
		where org = $1 and id = $2::uuid and state = 'draft' and version = $4`, org, d.ID, a.svc.NowTime().Time, d.Version, when)
	if err != nil {
		return err
	}
	if n == 0 {
		return errDraftChanged
	}
	return nil
}

// recordOutcome 發佈沒有成功:依「確定沒發」或「不知道」記回草稿,回傳要給呼叫端的錯誤
func (a *app) recordOutcome(ctx context.Context, st draftStore, p *model.Principal, org string, d Draft, when *time.Time, cause error) error {
	state, msg := stateDraft, strings.TrimSpace(cause.Error())
	var unknown *unknownOutcome
	isUnknown := errors.As(cause, &unknown)
	if isUnknown {
		state = stateUnconfirmed
		if when != nil {
			msg = "scheduling for " + when.Format(time.RFC3339) + " got no clear answer: " + msg
		}
	}
	_, err := st.db.Exec(ctx, `update omixor_facebook_drafts set state = $3, error = $4, updated_at = $5, version = version + 1
		where org = $1 and id = $2::uuid and state = 'publishing'`, org, d.ID, state, redact.Cap(msg, maxErrorLen), a.svc.NowTime().Time)
	if !isUnknown {
		if err != nil { // 草稿停在 publishing,之後會變成要人確認
			return errors.Join(cause, err)
		}
		return cause
	}
	a.svc.Audit(p, "integration.facebook.publish_unconfirmed", org, map[string]any{"draft": d.ID, "page": d.PageID})
	a.dropOrg(org)
	return service.Fail(502, "%s did not confirm whether the post was received (%s). Check the Page; the draft is held until an organization admin resolves it", platformName, msg)
}

// ResolveInput 人到專頁確認後的結果:published = 專頁(或排程清單)上有這則;retry = 沒有(或已取消),讓草稿可以重發
type ResolveInput struct {
	Confirm bool   `json:"confirm"`
	Outcome string `json:"outcome"`
}

// unlinkedSchedule 排程中但不知道貼文 id:取消排程(CancelScheduled 依 id 對草稿)收不到它
func (d Draft) unlinkedSchedule() bool { return d.State == stateScheduled && d.GraphPostID == "" }

// resolution 人工確認之後草稿要變成什麼
type resolution struct {
	state                    string
	scheduledAt, publishedAt *time.Time
}

func timePtr(t *model.Time) *time.Time {
	if t == nil {
		return nil
	}
	return &t.Time
}

// resolve 依草稿現況與人看到的結果決定下一個狀態;不需要人確認的草稿回 409
func (d Draft) resolve(outcome string, now time.Time) (resolution, error) {
	switch {
	case d.stateAt(now) == stateUnconfirmed:
		if outcome == outcomeRetry {
			return resolution{state: stateDraft, scheduledAt: timePtr(d.ScheduledAt)}, nil
		}
		when := timePtr(d.PublishAt)
		switch {
		case when == nil:
			return resolution{state: statePublished, scheduledAt: timePtr(d.ScheduledAt), publishedAt: &now}, nil
		case when.After(now): // 排程的還沒到時間:Facebook 上只是排程中
			return resolution{state: stateScheduled, scheduledAt: when}, nil
		}
		return resolution{state: statePublished, scheduledAt: when, publishedAt: when}, nil
	case d.unlinkedSchedule():
		if outcome == outcomeRetry {
			return resolution{state: stateDraft}, nil
		}
		when := timePtr(d.ScheduledAt)
		if when != nil && when.After(now) {
			return resolution{}, service.Fail(409, "Draft %s is scheduled for %s and is not published yet", d.ID, when.UTC().Format(time.RFC3339))
		}
		if when == nil {
			when = &now
		}
		return resolution{state: statePublished, scheduledAt: when, publishedAt: when}, nil
	}
	return resolution{}, service.Fail(409, "Draft %s is not waiting for confirmation", d.ID)
}

// Resolve 處理要人確認的草稿(和發佈同一個門檻:選 retry 等於允許再發一次)
func (a *app) Resolve(ctx context.Context, p *model.Principal, org, id string, in ResolveInput) (*Draft, error) {
	if err := a.publisherOn(p, org); err != nil {
		return nil, err
	}
	if !in.Confirm {
		return nil, errConfirm
	}
	if in.Outcome != outcomePublished && in.Outcome != outcomeRetry {
		return nil, service.Fail(400, "outcome must be published or retry")
	}
	st, err := a.drafts()
	if err != nil {
		return nil, err
	}
	d, err := st.get(ctx, org, id)
	if err != nil {
		return nil, err
	}
	now := a.svc.NowTime().Time
	next, err := d.resolve(in.Outcome, now)
	if err != nil {
		return nil, err
	}
	by := ""
	if next.state != stateDraft {
		by = a.svc.WhoActor(p)
	}
	n, err := st.db.Exec(ctx, `update omixor_facebook_drafts set state = $3, error = '', published_by = $4, published_at = $5, scheduled_at = $6, publish_at = null, updated_at = $7, version = version + 1
		where org = $1 and id = $2::uuid and version = $8`, org, d.ID, next.state, by, next.publishedAt, next.scheduledAt, now, d.Version)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errDraftChanged
	}
	a.svc.Audit(p, "integration.facebook.publish_resolve", org, map[string]any{"draft": d.ID, "page": d.PageID, "outcome": in.Outcome, "state": next.state})
	a.dropOrg(org)
	return a.GetDraft(ctx, p, org, d.ID)
}

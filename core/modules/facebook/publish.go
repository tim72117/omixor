package facebook

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// 發佈、排程與取消排程:這個模組裡唯一會「對外發聲」的地方。
//
//	誰能做:只有網頁登入的組織管理員(service.RequireWebPublisher,和旁白發佈同一個門檻);omx_ token(含管理員、代理、CLI)、
//	        OAuth、角色憑證一律 403;MCP 沒有任何對應的工具。模組裡會寫到 Graph 的只有這個檔(草稿的存與刪不呼叫 Graph,排程中的草稿不能改不能刪)
//	怎麼做:body 一定要帶 confirm: true(沒帶 400;server 的網頁層也要求,這裡再檢查一次);
//	        網頁層另外限流(群組 facebook-publish)並寫稽核 web.publish,這裡再寫一筆 integration.facebook.publish / .cancel
//	排程:Graph 的 scheduled_publish_time(Facebook 自己在時間到時發佈);時間要在 10 分鐘到 75 天之後,否則 400。沒給 when = 立刻發佈
//	圖片:草稿的圖片是組織附件(用 service 的附件 API 讀,上限 service.MaxAttachment),先用 multipart 上傳成「未發佈」的照片,
//	      再發一則帶 attached_media 的 feed 貼文;第二步失敗會盡力刪掉那張未發佈的照片
//	重複:送出前先在資料庫把草稿改成 publishing(見 publish_state.go),同一份草稿同時只能發一次、發佈中不能改也不能刪;
//	     送出給 Facebook 之後不因呼叫端斷線而取消,結果一定記回草稿
//	失敗:Facebook 明確拒絕 → 草稿回到 draft,error 寫上原因(對外安全的句子),可以修改後再試;
//	     結果不明(逾時、連線中斷、5xx、回應看不懂)→ unconfirmed,要人到專頁確認後處理(Resolve)才能再發;
//	     成功才改成 published 或 scheduled 並存下 Graph 的貼文 id

const (
	minLead = 10 * time.Minute
	maxLead = 75 * 24 * time.Hour
)

// PublishInput 發佈或排程。When 是 RFC 3339;沒給 = 立刻發佈
type PublishInput struct {
	Confirm bool   `json:"confirm"`
	When    string `json:"when,omitempty"`
	// Version 有給就要等於草稿現在的版本(確認框裡看到的內容),不然 409
	Version *int64 `json:"version,omitempty"`
}

// PublishResult 發佈的結果
type PublishResult struct {
	Draft       Draft  `json:"draft"`
	GraphPostID string `json:"graphPostId"`
	Scheduled   bool   `json:"scheduled"`
}

var errConfirm = service.Fail(400, "publishing needs confirm: true in the request body")

// checkSchedule 排程時間要在 10 分鐘到 75 天之後(Graph 的規則)
func checkSchedule(when string, now time.Time) (*time.Time, error) {
	when = strings.TrimSpace(when)
	if when == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, when)
	if err != nil {
		return nil, service.Fail(400, "when must be an RFC 3339 time, e.g. 2026-11-20T20:00:00+08:00")
	}
	switch lead := t.Sub(now); {
	case lead < minLead:
		return nil, service.Fail(400, "when must be at least 10 minutes from now")
	case lead > maxLead:
		return nil, service.Fail(400, "when must be at most 75 days from now")
	}
	t = t.UTC()
	return &t, nil
}

// publisherOn 發佈類(發佈、排程、處理結果不明)的門檻:網頁登入的組織管理員,而且組織有開這個功能
func (a *app) publisherOn(p *model.Principal, org string) error {
	if err := a.svc.RequireWebPublisher(p, org); err != nil {
		return err
	}
	return a.svc.RequireFeature(org, FeatureKey)
}

// Publish 立刻發佈或排程一份草稿
func (a *app) Publish(ctx context.Context, p *model.Principal, org, id string, in PublishInput) (*PublishResult, error) {
	if err := a.publisherOn(p, org); err != nil {
		return nil, err
	}
	if !in.Confirm {
		return nil, errConfirm
	}
	when, err := checkSchedule(in.When, a.now())
	if err != nil {
		return nil, err
	}
	st, err := a.drafts()
	if err != nil {
		return nil, err
	}
	d, err := st.get(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if d.State != stateDraft {
		return nil, service.Fail(409, "Draft %s is already %s", d.ID, d.State)
	}
	if err := checkVersion(d, in.Version); err != nil {
		return nil, err
	}
	if d.empty() {
		return nil, service.Fail(400, "the draft is empty: it needs a message, link or image")
	}
	sc, err := a.resolveOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	page, ok := sc.has(d.PageID)
	if !ok {
		return nil, service.Fail(409, "the draft's page is not among the managed pages; pick a page first")
	}
	// 佔住草稿:之後存、刪、再發都會被擋,直到有結果
	if err := a.claimPublish(ctx, st, org, d, when); err != nil {
		return nil, err
	}
	// 開始送出後就做完:瀏覽器關掉分頁也不能留下「Facebook 收到了、草稿還是未發佈」(post 自己有時限)
	ctx = context.WithoutCancel(ctx)
	postID, err := a.post(ctx, sc, page, p, org, d, when)
	if err != nil {
		return nil, a.recordOutcome(ctx, st, p, org, d, when, err)
	}
	return a.finishPublish(ctx, st, p, org, d, postID, when)
}

// post 向 Graph 發出貼文,回傳 Graph 的貼文 id
func (a *app) post(ctx context.Context, sc scope, page credPage, p *model.Principal, org string, d Draft, when *time.Time) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*upstreamLimit)
	defer cancel()
	f := url.Values{}
	if when != nil {
		f.Set("published", "false")
		f.Set("scheduled_publish_time", strconv.FormatInt(when.Unix(), 10))
	}
	message := d.Message
	photoID := ""
	if d.ImageAttachment != "" {
		data, mime, err := a.svc.GetAttachment(p, org, d.ImageAttachment)
		if err != nil {
			return "", service.Fail(409, "the draft's image attachment cannot be read; pick the image again")
		}
		obj, err := sc.g.postPhoto(ctx, page.Token, "/"+page.ID+"/photos", map[string]string{"published": "false"}, "image"+extOf(mime), mime, data)
		if err != nil {
			return "", err
		}
		if photoID = jStr(obj["id"]); photoID == "" {
			return "", errFormat
		}
		media, _ := json.Marshal(map[string]string{"media_fbid": photoID})
		f.Set("attached_media[0]", string(media))
		if d.Link != "" { // 有圖片時連結接在文字後面(feed 的 link 不能和 attached_media 一起用)
			message = strings.TrimSpace(strings.Join(nonEmpty(d.Message, d.Link), "\n\n"))
		}
	} else if d.Link != "" {
		f.Set("link", d.Link)
	}
	if message != "" {
		f.Set("message", message)
	}
	obj, err := sc.g.postForm(ctx, page.Token, "/"+page.ID+"/feed", f)
	if err != nil {
		if !rejected(err) { // 可能已經收下了:照片也許正掛在貼文上,不能刪
			return "", &unknownOutcome{err}
		}
		if photoID != "" { // 盡力清掉沒用到的未發佈照片
			_, _ = sc.g.delete(ctx, page.Token, "/"+photoID)
		}
		return "", err
	}
	postID := jStr(obj["id"])
	if postID == "" {
		postID = jStr(obj["post_id"])
	}
	if postID == "" {
		return "", &unknownOutcome{errFormat}
	}
	return postID, nil
}

func nonEmpty(l ...string) []string {
	var out []string
	for _, s := range l {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

func extOf(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	}
	return ".jpg"
}

// finishPublish Graph 成功之後:草稿改成 published 或 scheduled、記下貼文 id 與誰按的、寫稽核、清快取
func (a *app) finishPublish(ctx context.Context, st draftStore, p *model.Principal, org string, d Draft, postID string, when *time.Time) (*PublishResult, error) {
	now := a.svc.NowTime().Time
	state := statePublished
	var scheduled, publishedAt any // nil = 資料庫的 null
	if when != nil {
		state, scheduled = stateScheduled, *when
	} else {
		publishedAt = now
	}
	by := a.svc.WhoActor(p)
	_, err := st.db.Exec(ctx, `update omixor_facebook_drafts set state = $3, graph_post_id = $4, scheduled_at = $5, error = '', published_by = $6, published_at = $7, updated_at = $8, version = version + 1
		where org = $1 and id = $2::uuid`, org, d.ID, state, postID, scheduled, by, publishedAt, now)
	detail := map[string]any{"draft": d.ID, "page": d.PageID, "graphPostId": postID, "state": state}
	if when != nil {
		detail["scheduledAt"] = when.Format(time.RFC3339)
	}
	a.svc.Audit(p, "integration.facebook.publish", org, detail)
	a.dropOrg(org)
	if err != nil { // Facebook 已經發出去了,只是草稿沒更新成功:要讓人知道貼文 id,不能默默吞掉
		return nil, service.Fail(500, "The post was sent to Facebook (id %s) but the draft could not be updated; do not publish it again", postID)
	}
	out, err := st.get(ctx, org, d.ID)
	if err != nil {
		return nil, err
	}
	return &PublishResult{Draft: a.decorate(org, []Draft{out})[0], GraphPostID: postID, Scheduled: when != nil}, nil
}

// CancelInput 取消排程:Page 是貼文所在的專頁 id
type CancelInput struct {
	Confirm bool   `json:"confirm"`
	Page    string `json:"page"`
}

// CancelScheduled 刪掉還沒發佈的排程貼文(對外動作,同發佈的權限;但功能關掉時仍然能做,因為取消是阻止對外發出)。只刪「確認還沒發佈」的貼文:先向 Graph 查,已經發佈的 409;
// 對應的草稿(graph_post_id 相同)回到 draft、清掉排程時間。人工確認成排程的草稿沒有貼文 id,對不到,要另外用 Resolve 收掉
func (a *app) CancelScheduled(ctx context.Context, p *model.Principal, org, postID string, in CancelInput) (map[string]any, error) {
	if err := a.svc.RequireWebPublisher(p, org); err != nil {
		return nil, err
	}
	if !in.Confirm {
		return nil, errConfirm
	}
	if !validGraphID(postID) {
		return nil, service.Fail(404, "Scheduled post not found")
	}
	sc, err := a.resolveOrg(ctx, org)
	if err != nil {
		return nil, err
	}
	page, ok := sc.has(strings.TrimSpace(in.Page))
	if !ok {
		return nil, service.Fail(400, "page must be the id of a managed page")
	}
	if i := strings.Index(postID, "_"); i >= 0 && postID[:i] != page.ID {
		return nil, service.Fail(400, "the post does not belong to that page")
	}
	cctx, cancel := context.WithTimeout(ctx, upstreamLimit)
	defer cancel()
	obj, err := sc.g.get(cctx, page.Token, "/"+postID, url.Values{"fields": {"id,is_published,scheduled_publish_time"}})
	if err != nil {
		return nil, err
	}
	if pub, _ := obj["is_published"].(bool); pub || obj["scheduled_publish_time"] == nil && obj["is_published"] == nil {
		return nil, service.Fail(409, "this post is already published (or is not a scheduled post); only scheduled posts can be cancelled here")
	}
	if _, err := sc.g.delete(cctx, page.Token, "/"+postID); err != nil {
		return nil, err
	}
	if st, err := a.drafts(); err == nil {
		_, _ = st.db.Exec(ctx, `update omixor_facebook_drafts set state = 'draft', graph_post_id = '', scheduled_at = null, published_by = '', published_at = null, updated_at = $3, version = version + 1
			where org = $1 and graph_post_id = $2 and state = 'scheduled'`, org, postID, a.svc.NowTime().Time)
	}
	a.svc.Audit(p, "integration.facebook.cancel", org, map[string]any{"page": page.ID, "graphPostId": postID})
	a.dropOrg(org)
	return map[string]any{"id": postID, "cancelled": true}, nil
}

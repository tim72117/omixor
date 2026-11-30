package facebook

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"omixor-core/model"
	"omixor-core/moduledb"
	"omixor-core/service"
	"omixor-core/store"
)

// 貼文草稿(資料表 omixor_facebook_drafts):
//
//	讀:組織成員
//	存(新增與修改):任何組織成員(也包含 MCP 的 fb_draft_save);只有 state = draft 的能改
//	刪:草稿的作者或組織管理員;排程中(scheduled)的要先取消排程,發佈中與結果不明的要先有結果
//	版本:每次寫入 version 加一;修改時帶的 version 和現在不同就 409(畫面用來避免蓋掉別人的修改)
//	發佈與排程:只有組織管理員,見 publish.go
//
// 草稿存的是「想發什麼」:文字、連結、圖片(組織附件 id)、要發到哪個專頁、建議的發佈時間(scheduled_at,只是建議)。
// 不存任何權杖;專頁一定要在組織憑證裡(沒有憑證就不能存草稿)。

const (
	stateDraft     = "draft"
	stateScheduled = "scheduled"
	statePublished = "published"

	maxMessageRunes = 63206 // Facebook 貼文文字上限
	maxLinkLen      = 2000
	maxSourceLen    = 200
	maxDrafts       = 1000 // 一個組織最多幾份草稿(含已發佈的紀錄)
	maxErrorLen     = 500
	defaultDraftLim = 30
	maxDraftLim     = 200
)

var errNoDB = service.Fail(503, "the database is not available to this module on this server")

// Draft 一份草稿(輸出格式)
type Draft struct {
	ID       string `json:"id"`
	PageID   string `json:"pageId"`
	PageName string `json:"pageName"`
	Message  string `json:"message"`
	Link     string `json:"link"`
	// ImageAttachment 圖片的組織附件 id;ImageURL 是畫面用的 /api/attachments/<id>
	ImageAttachment string `json:"imageAttachment"`
	ImageURL        string `json:"imageUrl"`
	Source          string `json:"source"`
	State           string `json:"state"`
	// ScheduledAt 草稿階段是建議的發佈時間,排程後是 Facebook 要發佈的時間
	ScheduledAt    *model.Time      `json:"scheduledAt"`
	GraphPostID    string           `json:"graphPostId"`
	Error          string           `json:"error"`
	CreatedBy      string           `json:"createdBy"`
	CreatedByActor *model.ActorView `json:"createdByActor,omitempty"`
	CreatedAt      model.Time       `json:"createdAt"`
	UpdatedAt      model.Time       `json:"updatedAt"`
	PublishedBy    string           `json:"publishedBy"`
	PublishedAt    *model.Time      `json:"publishedAt"`
	Version        int64            `json:"version"`
	// PublishAt 發佈中或結果不明的這一次是排程到何時;null = 立刻發佈。其他狀態沒有意義
	PublishAt *model.Time `json:"publishAt"`

	authorID string
}

func (d Draft) empty() bool {
	return strings.TrimSpace(d.Message) == "" && strings.TrimSpace(d.Link) == "" && d.ImageAttachment == ""
}

const draftCols = `id::text, page_id, text, link, image_attachment, source, state, scheduled_at, graph_post_id, error, created_by, created_at, updated_at, published_by, published_at, version, publish_at`

type draftStore struct{ db moduledb.DB }

func (a *app) drafts() (draftStore, error) {
	db := dbOf(a.svc)
	if db == nil {
		return draftStore{}, errNoDB
	}
	return draftStore{db}, nil
}

// dbOf 模組的資料庫存取(store 是 PG 才有)
func dbOf(s *service.Service) moduledb.DB {
	if m, ok := s.Store.(interface{ ModuleDB() moduledb.DB }); ok {
		return m.ModuleDB()
	}
	return nil
}

func scanDraft(row moduledb.Row) (Draft, error) {
	var d Draft
	var sched, pub, publishAt *time.Time
	var created, updated time.Time
	if err := row.Scan(&d.ID, &d.PageID, &d.Message, &d.Link, &d.ImageAttachment, &d.Source, &d.State, &sched, &d.GraphPostID, &d.Error,
		&d.authorID, &created, &updated, &d.PublishedBy, &pub, &d.Version, &publishAt); err != nil {
		return Draft{}, err
	}
	d.CreatedAt, d.UpdatedAt = model.Time{Time: created}, model.Time{Time: updated}
	if sched != nil {
		d.ScheduledAt = &model.Time{Time: *sched}
	}
	if pub != nil {
		d.PublishedAt = &model.Time{Time: *pub}
	}
	if publishAt != nil {
		d.PublishAt = &model.Time{Time: *publishAt}
	}
	if d.ImageAttachment != "" {
		d.ImageURL = "/api/attachments/" + d.ImageAttachment
	}
	return d, nil
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

var errDraftNotFound = service.Fail(404, "Draft not found")

// get 取組織裡的一份草稿;id 格式不對或不在這個組織都是 404
func (s draftStore) get(ctx context.Context, org, id string) (Draft, error) {
	if !uuidRe.MatchString(id) {
		return Draft{}, errDraftNotFound
	}
	d, err := scanDraft(s.db.QueryRow(ctx, `select `+draftCols+` from omixor_facebook_drafts where org = $1 and id = $2::uuid`, org, id))
	if err != nil {
		if isNoRows(err) {
			return Draft{}, errDraftNotFound
		}
		return Draft{}, err
	}
	return d, nil
}

func isNoRows(err error) bool { return errors.Is(err, store.ErrNotFound) }

// decorate 補上顯示用的欄位:專頁名稱(讀過的快取或設定取的名稱)、作者
func (a *app) decorate(org string, ds []Draft) []Draft {
	var names map[string]Page
	if sc, err := a.resolveOrg(context.Background(), org); err == nil {
		names = a.known(sc)
		for i := range ds {
			ds[i].PageName = sc.name(ds[i].PageID, names[ds[i].PageID].Name)
		}
	}
	now := a.svc.NowTime().Time
	for i := range ds {
		ds[i].State = ds[i].stateAt(now)
		if ds[i].PageName == "" {
			ds[i].PageName = ds[i].PageID
		}
		ds[i].CreatedBy, ds[i].CreatedByActor = a.svc.WhoPresent(ds[i].authorID)
		if ds[i].PublishedBy != "" {
			ds[i].PublishedBy, _ = a.svc.WhoPresent(ds[i].PublishedBy)
		}
	}
	return ds
}

// DraftQuery 列草稿
type DraftQuery struct {
	State string // draft、scheduled、published、all(空白 = all)
	Page  string // 專頁 id 或名稱
	Limit int
}

// DraftList 草稿清單(新的在前)與符合條件的總數
type DraftList struct {
	Drafts []Draft `json:"drafts"`
	Total  int     `json:"total"`
}

var draftStates = []string{stateDraft, stateScheduled, statePublished, "all"}

// ListDrafts 組織成員讀
func (a *app) ListDrafts(ctx context.Context, p *model.Principal, org string, q DraftQuery) (*DraftList, error) {
	if err := a.memberOn(p, org); err != nil {
		return nil, err
	}
	st, err := a.drafts()
	if err != nil {
		return nil, err
	}
	state := q.State
	if state == "" {
		state = "all"
	}
	if !contains(draftStates, state) {
		return nil, service.Fail(400, "status must be one of draft, scheduled, published, all")
	}
	pageID := ""
	if q.Page != "" {
		if pageID, err = a.pageIDOf(ctx, org, q.Page); err != nil {
			return nil, err
		}
	}
	limit := q.Limit
	if limit == 0 {
		limit = defaultDraftLim
	}
	limit = min(maxDraftLim, max(1, limit))
	where, args := `org = $1`, []any{org}
	if state != "all" {
		args = append(args, state)
		where += ` and state = $` + strconv.Itoa(len(args))
	}
	if pageID != "" {
		args = append(args, pageID)
		where += ` and page_id = $` + strconv.Itoa(len(args))
	}
	out := &DraftList{Drafts: []Draft{}}
	if err := st.db.QueryRow(ctx, `select count(*) from omixor_facebook_drafts where `+where, args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := st.db.Query(ctx, `select `+draftCols+` from omixor_facebook_drafts where `+where+` order by updated_at desc, id limit $`+strconv.Itoa(len(args)+1), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		d, err := scanDraft(rows)
		if err != nil {
			return nil, err
		}
		out.Drafts = append(out.Drafts, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out.Drafts = a.decorate(org, out.Drafts)
	return out, nil
}

// GetDraft 組織成員讀
func (a *app) GetDraft(ctx context.Context, p *model.Principal, org, id string) (*Draft, error) {
	if err := a.memberOn(p, org); err != nil {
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
	return &a.decorate(org, []Draft{d})[0], nil
}

// pageIDOf 專頁 id 或名稱 → id(要在管理中的專頁裡)
func (a *app) pageIDOf(ctx context.Context, org, ref string) (string, error) {
	sc, err := a.resolveOrg(ctx, org)
	if err != nil {
		return "", err
	}
	ts, err := a.targets(ctx, sc, ref)
	if err != nil {
		return "", err
	}
	return ts[0].ID, nil
}

// DraftInput 存草稿:沒給(nil)的欄位不動,給空字串 = 清掉。id 空白 = 新增
type DraftInput struct {
	ID              string  `json:"id,omitempty"`
	PageID          *string `json:"pageId,omitempty"`
	Page            *string `json:"page,omitempty"` // 專頁 id 或名稱(MCP 用)
	Message         *string `json:"message,omitempty"`
	Link            *string `json:"link,omitempty"`
	ImageAttachment *string `json:"imageAttachment,omitempty"`
	ProposedTime    *string `json:"proposedTime,omitempty"` // RFC 3339;只是建議,人決定真正的排程
	Source          *string `json:"source,omitempty"`
	// Version 修改時有給就要等於草稿現在的版本,不然 409
	Version *int64 `json:"version,omitempty"`
}

var errDraftChanged = service.Fail(409, "The draft changed in the meantime; reload it")

// checkVersion expected 是 nil = 呼叫端不檢查
func checkVersion(d Draft, expected *int64) error {
	if expected != nil && *expected != d.Version {
		return errDraftChanged
	}
	return nil
}

func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' {
			return -1
		}
		return r
	}, s)
}

// checkLink 只收 http 或 https、有主機、沒有帳密的網址;空字串清掉
func checkLink(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxLinkLen || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", service.Fail(400, "link must be an http or https URL (at most %d characters)", maxLinkLen)
	}
	return raw, nil
}

// apply 把輸入套到草稿並檢查格式(不含專頁與附件,那兩個要查資料)
func (in DraftInput) apply(d *Draft) error {
	if in.Message != nil {
		m := cleanText(*in.Message)
		if len([]rune(m)) > maxMessageRunes {
			return service.Fail(400, "message must be at most %d characters", maxMessageRunes)
		}
		d.Message = m
	}
	if in.Link != nil {
		l, err := checkLink(*in.Link)
		if err != nil {
			return err
		}
		d.Link = l
	}
	if in.Source != nil {
		s := strings.TrimSpace(cleanText(*in.Source))
		if len(s) > maxSourceLen {
			return service.Fail(400, "source must be at most %d characters", maxSourceLen)
		}
		d.Source = s
	}
	if in.ProposedTime != nil {
		v := strings.TrimSpace(*in.ProposedTime)
		if v == "" {
			d.ScheduledAt = nil
		} else {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return service.Fail(400, "proposed_time must be ISO 8601, e.g. 2026-11-20T20:00:00+08:00")
			}
			d.ScheduledAt = &model.Time{Time: t.UTC()}
		}
	}
	return nil
}

// count 組織的草稿份數(含已發佈的紀錄)
func (s draftStore) count(ctx context.Context, org string) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, `select count(*) from omixor_facebook_drafts where org = $1`, org).Scan(&n)
	return n, err
}

// importDraft 照原樣寫入一份匯入的草稿(狀態、貼文 id、時間);同 id 已經有就不動
func (s draftStore) importDraft(ctx context.Context, org string, d Draft) error {
	var published any
	if d.PublishedAt != nil {
		published = d.PublishedAt.Time
	}
	_, err := s.db.Exec(ctx, `insert into omixor_facebook_drafts (id, org, page_id, text, link, source, state, scheduled_at, graph_post_id, created_by, created_at, updated_at, published_by, published_at)
		values ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) on conflict (id) do nothing`,
		d.ID, org, d.PageID, d.Message, d.Link, d.Source, d.State, schedArg(d), d.GraphPostID, d.authorID, d.CreatedAt.Time, d.UpdatedAt.Time, d.PublishedBy, published)
	return err
}

// SaveDraft 任何組織成員(角色憑證不行:路由只收人的 token,MCP 角色端點沒有這個工具)。回傳存好的草稿
func (a *app) SaveDraft(ctx context.Context, p *model.Principal, org string, in DraftInput) (*Draft, error) {
	if p.Agent != nil || p.ReadOnly {
		return nil, service.Fail(403, "this credential cannot save drafts; use a user token")
	}
	sc, err := a.resolve(ctx, p, org)
	if err != nil {
		return nil, err
	}
	st, err := a.drafts()
	if err != nil {
		return nil, err
	}
	var d Draft
	isNew := in.ID == ""
	if isNew {
		n, err := st.count(ctx, org)
		if err != nil {
			return nil, err
		}
		if n >= maxDrafts {
			return nil, service.Fail(409, "this organization already has %d drafts; delete some first", maxDrafts)
		}
		d = Draft{State: stateDraft, authorID: a.svc.WhoActor(p)}
		if len(sc.pages) > 0 {
			d.PageID = sc.pages[0].ID
		}
	} else if d, err = st.get(ctx, org, in.ID); err != nil {
		return nil, err
	} else if d.State != stateDraft {
		return nil, service.Fail(409, "Draft %s is %s and cannot be edited", d.ID, d.State)
	} else if err := checkVersion(d, in.Version); err != nil {
		return nil, err
	}
	if err := in.apply(&d); err != nil {
		return nil, err
	}
	if err := a.applyPage(ctx, sc, in, &d); err != nil {
		return nil, err
	}
	if err := a.applyImage(p, org, in, &d); err != nil {
		return nil, err
	}
	if d.empty() {
		return nil, service.Fail(400, "A draft needs at least one of message, link or image")
	}
	d.Error = "" // 改過內容,上次發佈失敗的訊息就過期了
	now := a.svc.NowTime().Time
	if isNew {
		d.ID = strings.ToLower(model.NewUUID())
		_, err = st.db.Exec(ctx, `insert into omixor_facebook_drafts (id, org, page_id, text, link, image_attachment, source, state, scheduled_at, created_by, created_at, updated_at)
			values ($1::uuid, $2, $3, $4, $5, $6, $7, 'draft', $8, $9, $10, $10)`,
			d.ID, org, d.PageID, d.Message, d.Link, d.ImageAttachment, d.Source, schedArg(d), d.authorID, now)
	} else {
		var n int64
		n, err = st.db.Exec(ctx, `update omixor_facebook_drafts set page_id = $3, text = $4, link = $5, image_attachment = $6, source = $7, scheduled_at = $8, error = '', updated_at = $9, version = version + 1
			where org = $1 and id = $2::uuid and state = 'draft' and version = $10`,
			org, d.ID, d.PageID, d.Message, d.Link, d.ImageAttachment, d.Source, schedArg(d), now, d.Version)
		if err == nil && n == 0 { // 讀了之後別人剛改過、發佈或排程了
			return nil, errDraftChanged
		}
	}
	if err != nil {
		return nil, err
	}
	a.svc.Audit(p, "integration.facebook.draft_save", org, map[string]any{"draft": d.ID, "page": d.PageID, "new": isNew})
	out, err := st.get(ctx, org, d.ID)
	if err != nil {
		return nil, err
	}
	return &a.decorate(org, []Draft{out})[0], nil
}

func schedArg(d Draft) any {
	if d.ScheduledAt == nil {
		return nil
	}
	return d.ScheduledAt.Time
}

// applyPage pageId 或 page(id 或名稱)換成要發的專頁,一定要在管理中的專頁裡
func (a *app) applyPage(ctx context.Context, sc scope, in DraftInput, d *Draft) error {
	ref := ""
	switch {
	case in.PageID != nil:
		ref = *in.PageID
	case in.Page != nil:
		ref = *in.Page
	default:
		return nil
	}
	if strings.TrimSpace(ref) == "" {
		return service.Fail(400, "page is required")
	}
	ts, err := a.targets(ctx, sc, ref)
	if err != nil {
		return err
	}
	d.PageID = ts[0].ID
	return nil
}

// applyImage 圖片是組織已經有的附件(畫面先用附件上傳);空字串清掉
func (a *app) applyImage(p *model.Principal, org string, in DraftInput, d *Draft) error {
	if in.ImageAttachment == nil {
		return nil
	}
	id := strings.TrimSpace(*in.ImageAttachment)
	id = strings.TrimPrefix(id, "/api/attachments/")
	if id == "" {
		d.ImageAttachment = ""
		return nil
	}
	if !service.ValidAttachmentID(id) {
		return service.Fail(400, "imageAttachment must be an attachment id like <32 hex>.png")
	}
	if _, _, err := a.svc.GetAttachment(p, org, id); err != nil {
		return service.Fail(400, "imageAttachment %s does not exist in this organization", id)
	}
	d.ImageAttachment = id
	return nil
}

// DeleteDraft 草稿的作者或組織管理員;排程中的要先取消排程
func (a *app) DeleteDraft(ctx context.Context, p *model.Principal, org, id string) (map[string]any, error) {
	if p.Agent != nil || p.ReadOnly {
		return nil, service.Fail(403, "this credential cannot delete drafts; use a user token")
	}
	if err := a.svc.RequireViewer(p, org); err != nil {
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
	if who := a.svc.WhoActor(p); who == "" || who != d.authorID {
		if err := a.svc.RequireOrgAdmin(p, org); err != nil {
			return nil, service.Fail(403, "only the author or an organization admin can delete this draft")
		}
	}
	if err := deletable(d); err != nil {
		return nil, err
	}
	n, err := st.db.Exec(ctx, `delete from omixor_facebook_drafts where org = $1 and id = $2::uuid and state in ('draft', 'published')`, org, d.ID)
	if err != nil {
		return nil, err
	}
	if n == 0 { // 讀了之後別人剛開始發佈
		return nil, errDraftChanged
	}
	a.svc.Audit(p, "integration.facebook.draft_delete", org, map[string]any{"draft": d.ID, "page": d.PageID})
	return map[string]any{"id": d.ID, "deleted": true}, nil
}

func deletable(d Draft) error {
	switch d.State {
	case stateScheduled:
		if d.unlinkedSchedule() {
			return service.Fail(409, "this draft is marked as scheduled without a Facebook post id; an organization admin must resolve it first")
		}
		return service.Fail(409, "this draft is scheduled on Facebook; cancel the scheduled post first")
	case statePublishing:
		return service.Fail(409, "this draft is being published; wait for the result")
	case stateUnconfirmed:
		return service.Fail(409, "the outcome of publishing this draft is unknown; an organization admin must resolve it first")
	}
	return nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

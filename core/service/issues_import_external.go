package service

import (
	"sort"
	"strings"
	"unicode/utf8"

	"omixor-core/model"
)

// 外部來源(Jira 等)的 Issue 匯入:給同一個程式裡的外掛呼叫(沒有 HTTP 路由、MCP 工具),
// 外掛負責連線與轉換格式,這裡負責授權、驗證、署名對應、冪等寫入與稽核。
// 和 issues_import.go 的 ImportIssues / ImportIssuesWith(搬自己的資料、保留 id 與 key)不同:這裡的 Issue 由外部連結認出,key 由伺服器發

// 單次呼叫的上限(超過整批回 400,什麼都不寫)
const (
	ExternalImportMaxItems       = 200       // 一次最多幾筆 Issue
	ExternalImportMaxBody        = 256 << 10 // 內文位元組上限
	ExternalImportMaxTitle       = 1000      // 標題位元組上限
	ExternalImportMaxComments    = 1000      // 每筆 Issue 的留言數上限
	ExternalImportMaxCommentText = 64 << 10  // 每則留言位元組上限
	externalMaxAttachments       = 200       // 每筆 Issue 帶的附件 id 數上限
	externalMaxPrefix            = 20
)

// ExternalComment 外部來的一則留言;ExternalID 是外部系統的留言 id(同一則留言重匯入要給同一個)
type ExternalComment struct {
	ExternalID string     `json:"externalId"`
	Author     string     `json:"author"`
	At         model.Time `json:"at"`
	Text       string     `json:"text"`
}

// ExternalIssue 外部來的一筆 Issue。ExternalLink(例如 Jira 的 <base>/browse/KEY-1)是辨識用的鍵,存在 Issue.Link
// (和舊 console 的 Jira 匯入同一個欄位、同一個比對方式:完全相同的字串才算同一筆),必填
type ExternalIssue struct {
	ExternalLink string   `json:"externalLink"`
	Source       string   `json:"source,omitempty"` // 例如 "Jira KEY-1"
	Title        string   `json:"title"`
	Body         string   `json:"body,omitempty"`
	Status       string   `json:"status,omitempty"`   // open、closed;其他當 open
	Priority     string   `json:"priority,omitempty"` // 不認得當 normal
	Labels       []string `json:"labels,omitempty"`
	// Project 只在新增時用(專案 id;空 = 組織層級);已存在的 Issue 不搬專案。專案要存在而且有代號,否則這一筆記錄錯誤
	Project string `json:"project,omitempty"`
	// Author 建立者(外部的人名或 email)。對應規則見 ImportExternalIssues。外部的指派人不對應:Issue.Assignee 是組織的角色,
	// 外部的人沒有對應的角色,要保留請由外掛寫進內文或標籤
	Author    string            `json:"author,omitempty"`
	CreatedAt model.Time        `json:"createdAt,omitempty"`
	UpdatedAt model.Time        `json:"updatedAt,omitempty"`
	ClosedAt  *model.Time       `json:"closedAt,omitempty"`
	Comments  []ExternalComment `json:"comments,omitempty"`
	// AttachmentIDs 外掛已經用 ImportAttachment 存好的附件 id(內文與留言裡用 /api/attachments/<id> 引用);這裡只檢查格式並計數
	AttachmentIDs []string `json:"attachmentIds,omitempty"`
}

// ExternalImportOptions 匯入選項
type ExternalImportOptions struct {
	// CommentIDPrefix 匯入留言的 id 前綴(必填,小寫英數與 - _,例如 "jira-"):留言 id = 前綴 + ExternalID。
	// 重匯入只取代 id 帶這個前綴的留言,其他留言(人在 omixor 裡留的)原樣保留
	CommentIDPrefix string
	// DefaultAuthor 外部資料沒有作者時的署名(落到幽靈 actor);空 = "external import"
	DefaultAuthor string
}

// ExternalImportItemError 某一筆失敗(其他筆照常處理)
type ExternalImportItemError struct {
	Index int    `json:"index"` // items 裡的位置(從 0)
	Link  string `json:"link"`
	Error string `json:"error"`
}

// ExternalImportResult 匯入結果。Skipped = 已存在而且內容完全相同
type ExternalImportResult struct {
	Org         string                    `json:"org"`
	Created     int                       `json:"created"`
	Updated     int                       `json:"updated"`
	Skipped     int                       `json:"skipped"`
	Comments    int                       `json:"comments"`    // 寫入(新增或更新)的 Issue 所帶的匯入留言數
	Attachments int                       `json:"attachments"` // 寫入的 Issue 所帶的附件 id 數
	Errors      []ExternalImportItemError `json:"errors,omitempty"`
}

// ImportExternalIssues 匯入外部來源的 Issue(組織管理員;角色憑證 403)。可重跑:
//   - 冪等:以 ExternalLink 對應已存在的 Issue(含垃圾桶:在垃圾桶裡的記錄錯誤、不重建)。沒有就新增(key 由伺服器發,
//     保留外部的建立與更新時間),有就只更新匯入的欄位:標題、內文、狀態(含 closedAt)、優先度、來源、標籤、匯入的留言;
//     專案、指派、repo、建立者、版本以外的欄位不動。沒有任何變化的不寫入(算 Skipped)。
//   - 留言:id = CommentIDPrefix + ExternalID。重匯入時 id 帶這個前綴的整批換成最新的(外部刪掉的也跟著刪),
//     其他留言保留,全部依時間排序。這裡直接寫存放處(一般 UpdateIssue 對非伺服器管理員只能附加留言),在 Issue 的鎖裡進行。
//   - 署名(建立者、留言作者):只用「組織成員(email、handle 等 ResolveActor 認得的寫法)、本組織角色、系統 actor、呼叫者本人」,
//     不分呼叫者是不是伺服器管理員;對不上的一律落到幽靈 actor(sys_legacy_i<雜湊>,名稱 = 原值,同一個字串永遠同一個),
//     不建立使用者、不寫別名。外掛有 email 時請傳 email,才對得到成員。
//   - 標籤經 model.CleanLabels;受限專案:只能放進呼叫者看得到的專案,已存在的 Issue 看不到的當作失敗。
//   - 上限(ExternalImportMax*)、CommentIDPrefix 格式、items 為空或超過上限整批 400。單筆問題(沒有連結或標題、連結重複、專案不對…)
//     記在 Errors,其他筆照常處理。
//
// 稽核 issues.import(只有筆數,不含內文)。圖片請外掛先用 ImportAttachment 存好,再把 id 放進 AttachmentIDs
func (s *Service) ImportExternalIssues(p *model.Principal, org string, items []ExternalIssue, opt ExternalImportOptions) (*ExternalImportResult, error) {
	if err := s.needOrgAdmin(p, org); err != nil {
		return nil, err
	}
	if err := checkExternalImport(items, &opt); err != nil {
		return nil, err
	}
	acc, err := s.newProjectAccess(p, org)
	if err != nil {
		return nil, err
	}
	all, err := s.Store.ListIssuesWithDeleted(org)
	if err != nil {
		return nil, err
	}
	byLink := map[string]model.Issue{}
	for _, i := range all {
		if i.Link != "" {
			if _, ok := byLink[i.Link]; !ok {
				byLink[i.Link] = i
			}
		}
	}
	w := s.newImportWho(p, org)
	w.lenient = false // 對應規則固定,不因呼叫者是伺服器管理員而建使用者
	x := &externalImport{s: s, p: p, org: org, acc: acc, who: w, opt: opt, res: &ExternalImportResult{Org: org}}
	seen := map[string]bool{}
	for idx, it := range items {
		it.ExternalLink = strings.TrimSpace(it.ExternalLink)
		var err error
		switch {
		case it.ExternalLink == "":
			err = fail(400, "沒有 externalLink")
		case seen[it.ExternalLink]:
			err = fail(400, "externalLink 重複")
		case strings.TrimSpace(it.Title) == "":
			err = fail(400, "沒有 title")
		default:
			seen[it.ExternalLink] = true
			err = x.one(it, byLink)
		}
		if err != nil {
			x.res.Errors = append(x.res.Errors, ExternalImportItemError{Index: idx, Link: it.ExternalLink, Error: err.Error()})
		}
	}
	r := x.res
	s.Audit(p, "issues.import", org, map[string]any{"external": true, "created": r.Created, "updated": r.Updated, "skipped": r.Skipped, "errors": len(r.Errors)})
	return r, nil
}

// checkExternalImport 整批的上限與選項檢查(整理 opt)
func checkExternalImport(items []ExternalIssue, opt *ExternalImportOptions) error {
	if len(items) == 0 {
		return fail(400, "沒有要匯入的 Issue")
	}
	if len(items) > ExternalImportMaxItems {
		return fail(400, "一次最多匯入 %d 筆,收到 %d 筆", ExternalImportMaxItems, len(items))
	}
	pre := opt.CommentIDPrefix
	if pre == "" || len(pre) > externalMaxPrefix || strings.Trim(pre, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
		return fail(400, "CommentIDPrefix 要是小寫英數與 - _(最長 %d 字)", externalMaxPrefix)
	}
	if strings.TrimSpace(opt.DefaultAuthor) == "" {
		opt.DefaultAuthor = "external import"
	}
	for k, it := range items {
		ref := it.ExternalLink
		switch {
		case len(it.Body) > ExternalImportMaxBody:
			return fail(400, "第 %d 筆(%s)的內文超過 %d 位元組", k+1, ref, ExternalImportMaxBody)
		case len(it.Title) > ExternalImportMaxTitle:
			return fail(400, "第 %d 筆(%s)的標題超過 %d 位元組", k+1, ref, ExternalImportMaxTitle)
		case len(it.Comments) > ExternalImportMaxComments:
			return fail(400, "第 %d 筆(%s)的留言超過 %d 則", k+1, ref, ExternalImportMaxComments)
		case len(it.AttachmentIDs) > externalMaxAttachments:
			return fail(400, "第 %d 筆(%s)的附件超過 %d 個", k+1, ref, externalMaxAttachments)
		}
		for _, c := range it.Comments {
			if len(c.Text) > ExternalImportMaxCommentText || !utf8.ValidString(c.Text) {
				return fail(400, "第 %d 筆(%s)有留言超過 %d 位元組或不是 UTF-8", k+1, ref, ExternalImportMaxCommentText)
			}
		}
	}
	return nil
}

// externalImport 一次匯入的共用狀態
type externalImport struct {
	s   *Service
	p   *model.Principal
	org string
	acc *projectAccess
	who *importWho
	opt ExternalImportOptions
	res *ExternalImportResult
}

// actor 外部的人 → actor id(沒有作者用 DefaultAuthor)
func (x *externalImport) actor(raw string) (string, error) { return x.who.id(raw, x.opt.DefaultAuthor) }

// comments 外部留言 → 本機留言(id 加前綴、作者對應、沒有時間用 fallback、依時間排序;略過沒有 ExternalID 或空白文字的)
func (x *externalImport) comments(list []ExternalComment, fallback model.Time) ([]model.Comment, error) {
	out := make([]model.Comment, 0, len(list))
	for _, c := range list {
		id := strings.TrimSpace(c.ExternalID)
		if id == "" || strings.TrimSpace(c.Text) == "" {
			continue
		}
		a, err := x.actor(c.Author)
		if err != nil {
			return nil, err
		}
		at := c.At
		if at.IsZero() {
			at = fallback
		}
		out = append(out, model.Comment{ID: x.opt.CommentIDPrefix + id, Author: a, At: at, Text: c.Text})
	}
	sortComments(out)
	return out, nil
}

func sortComments(cs []model.Comment) {
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].At.Before(cs[j].At.Time) })
}

// fields 匯入的欄位(新增與更新共用):狀態、優先度、標籤整理過
func externalFields(it ExternalIssue) (status, priority string, labels []string) {
	status, priority = it.Status, it.Priority
	if !model.OneOf(status, model.IssueStatuses) {
		status = "open"
	}
	if !model.OneOf(priority, model.IssuePriorities) {
		priority = "normal"
	}
	return status, priority, model.CleanLabels(it.Labels)
}

// one 處理一筆:link 對得到就更新,否則新增
func (x *externalImport) one(it ExternalIssue, byLink map[string]model.Issue) error {
	for _, id := range it.AttachmentIDs {
		if !ValidAttachmentID(id) {
			return fail(400, "附件 id 格式不對:%s", id)
		}
	}
	if cur, ok := byLink[it.ExternalLink]; ok {
		if cur.DeletedAt != nil {
			return fail(409, "這筆已經在垃圾桶裡(%s),不重建;要匯入請先還原", cur.Key)
		}
		return x.update(cur.ID, it)
	}
	return x.create(it)
}

func (x *externalImport) create(it ExternalIssue) error {
	by, err := x.actor(it.Author)
	if err != nil {
		return err
	}
	project := ""
	if it.Project != "" {
		if project, err = x.s.issueProject(x.acc, x.org, it.Project); err != nil {
			return err
		}
	}
	created := it.CreatedAt
	if created.IsZero() {
		created = x.s.mt()
	}
	updated := it.UpdatedAt
	if updated.IsZero() {
		updated = created
	}
	cs, err := x.comments(it.Comments, created)
	if err != nil {
		return err
	}
	status, priority, labels := externalFields(it)
	i := model.Issue{Project: project, Title: strings.TrimSpace(it.Title), Body: it.Body, Status: status, Priority: priority, Labels: labels,
		Source: it.Source, Link: it.ExternalLink, CreatedBy: by, CreatedAt: created, UpdatedAt: updated, Comments: cs}
	if status == "closed" {
		i.ClosedAt = closedAtOf(it.ClosedAt, updated)
	}
	if _, err := x.s.Store.CreateIssue(x.org, i); err != nil {
		return issueStoreErr(err)
	}
	x.res.Created++
	x.res.Comments += len(cs)
	x.res.Attachments += len(it.AttachmentIDs)
	return nil
}

func closedAtOf(given *model.Time, fallback model.Time) *model.Time {
	if given != nil && !given.IsZero() {
		return given
	}
	return &fallback
}

// update 更新已存在的(Issue 的鎖裡讀了再寫)
func (x *externalImport) update(id string, it ExternalIssue) error {
	imported, err := x.comments(it.Comments, x.s.mt())
	if err != nil {
		return err
	}
	mu := x.s.issueLock(x.org, id)
	mu.Lock()
	n, closing, err := x.patch(id, it, imported)
	mu.Unlock()
	if err != nil {
		return err
	}
	if n == nil {
		x.res.Skipped++
		return nil
	}
	if closing {
		x.s.closeIssueTasks(x.p, x.org, *n)
	}
	x.res.Updated++
	x.res.Comments += len(imported)
	x.res.Attachments += len(it.AttachmentIDs)
	return nil
}

// patch update 的讀了再改;沒有變化回 n = nil。closing = 這次從開著變成關閉
func (x *externalImport) patch(id string, it ExternalIssue, imported []model.Comment) (n *model.Issue, closing bool, err error) {
	cur, err := x.s.Store.GetIssue(x.org, id)
	if err != nil {
		return nil, false, x.s.issueWriteErr(x.org, id, err)
	}
	if err := x.acc.issueErr(cur, it.ExternalLink); err != nil {
		return nil, false, err
	}
	m := *cur
	status, priority, labels := externalFields(it)
	m.Title, m.Body, m.Status, m.Priority, m.Source, m.Labels = strings.TrimSpace(it.Title), it.Body, status, priority, it.Source, labels
	if status != cur.Status {
		m.ClosedAt = nil
		if status == "closed" {
			m.ClosedAt = closedAtOf(it.ClosedAt, x.s.mt())
		}
	}
	m.Comments = mergeImportedComments(cur.Comments, imported, x.opt.CommentIDPrefix)
	if same(m, *cur) {
		return nil, false, nil
	}
	m.UpdatedAt = it.UpdatedAt
	if m.UpdatedAt.IsZero() {
		m.UpdatedAt = x.s.mt()
	}
	w := m
	w.Version = 0 // 不做樂觀鎖(Issue 的鎖已經擋掉同一個實例的並行)
	if sameComments(m.Comments, cur.Comments) {
		w.Comments = nil // 留言沒變:不動存放處裡的留言
	}
	if err := x.s.Store.UpdateIssue(x.org, w); err != nil {
		return nil, false, x.s.issueWriteErr(x.org, id, err)
	}
	return &m, status == "closed" && cur.Status != "closed", nil
}

// mergeImportedComments 保留 cur 裡 id 不帶 prefix 的留言,加上這次匯入的(帶 prefix 的舊留言整批丟掉),依時間排序
func mergeImportedComments(cur, imported []model.Comment, prefix string) []model.Comment {
	out := make([]model.Comment, 0, len(cur)+len(imported))
	for _, c := range cur {
		if !strings.HasPrefix(c.ID, prefix) {
			out = append(out, c)
		}
	}
	out = append(out, imported...)
	sortComments(out)
	return out
}

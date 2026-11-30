package jira

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"omixor-core/model"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 匯入:一次呼叫同步讀「一頁」Jira Issue(含留言、圖片附件),交給核心的 Service.ImportExternalIssues 冪等寫入(沒有背景工作、沒有新表)。
// 還有下一頁時回 nextCursor,呼叫端帶著它再呼叫(同樣的查詢)接著匯入。
//
// 上限(都是硬的):
//
//	每次呼叫最多 maxPerCall(100)筆 Issue,預設 defaultPerCall(50);每筆最多 200 則留言(超過截掉並警告)
//	每筆最多處理 20 個附件、每次呼叫最多下載 100 張圖、單張不超過 core 的附件上限
//	整次呼叫的時限 importTimeout(約 100 秒):到時已讀完的先寫進去,回 timedOut,nextCursor 是「這一頁」的游標(重呼叫同一頁,已匯入的算 skipped、圖片不重下載)
//	每個組織同一時間只能有一個匯入,兩次匯入至少隔 gapBetweenImports(10 秒):違反回 429(單一程式內的閘門;多副本各算各的)

const (
	defaultPerCall     = 50
	maxPerCall         = 100
	maxProjectsPerCall = 20
	maxJQLLen          = 2000
	gapBetweenImports  = 10 * time.Second
)

// importTimeout 一次匯入呼叫的總時限(var:測試可以縮短)
var importTimeout = 100 * time.Second

// ImportInput 匯入的參數(REST 的 body 與 MCP 工具的參數相同)
type ImportInput struct {
	// Projects Jira 專案代碼(必填,最多 20 個)
	Projects []string `json:"projects"`
	// JQL 額外的篩選條件(接在專案條件後面用 AND 串起來;不可以含 ORDER BY,一律依建立時間由舊到新)
	JQL string `json:"jql,omitempty"`
	// IncludeClosed 預設只匯入還沒完成的(statusCategory != Done);true 連已完成的一起(匯入後是已關閉)
	IncludeClosed bool `json:"includeClosed,omitempty"`
	// Max 這次最多幾筆(1 到 100,預設 50)
	Max int `json:"max,omitempty"`
	// Cursor 上一次回的 nextCursor(查詢要一樣)
	Cursor string `json:"cursor,omitempty"`
}

// FetchError 某一筆 Issue 讀取失敗(留言讀不到等;其他筆照常處理)
type FetchError struct {
	Key   string `json:"key"`
	Error string `json:"error"`
}

// ImportResult 一次呼叫的結果:core 的匯入結果(created、updated、skipped、comments、attachments、errors)加上這一頁的資訊
type ImportResult struct {
	service.ExternalImportResult
	// Fetched 這一頁從 Jira 讀到幾筆
	Fetched int `json:"fetched"`
	// Total 符合條件的總筆數(Jira Cloud 的新搜尋端點不提供,此時省略)
	Total *int `json:"total,omitempty"`
	// Images 這一頁存好(或本來就有)的圖片數
	Images int `json:"images"`
	// NextCursor 還有下一頁時的游標
	NextCursor string `json:"nextCursor,omitempty"`
	// TimedOut 時間到了、這一頁沒處理完;NextCursor(可能是空的)是這一頁的游標,重呼叫同一個請求即可
	TimedOut bool `json:"timedOut,omitempty"`
	// More 還沒匯入完:NextCursor 不是空的,或 TimedOut
	More        bool         `json:"more"`
	FetchErrors []FetchError `json:"fetchErrors,omitempty"`
	Warnings    []string     `json:"warnings,omitempty"`
}

var projectKeyRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,49}$`)
var orderByRe = regexp.MustCompile(`(?i)\border\s+by\b`)

// checkInput 檢查參數,回傳整理過的專案代碼、JQL、每頁筆數
func checkInput(in ImportInput) (projects []string, jql string, max int, err error) {
	for _, p := range in.Projects {
		if p = strings.TrimSpace(p); p == "" || containsFold(projects, p) {
			continue
		}
		if !projectKeyRe.MatchString(p) {
			return nil, "", 0, service.Fail(400, "invalid Jira project key %q (letters, digits and underscore, starting with a letter)", clip(p, 40))
		}
		projects = append(projects, p)
	}
	extra := strings.TrimSpace(in.JQL)
	switch {
	case len(projects) == 0:
		return nil, "", 0, service.Fail(400, "projects is required: give at least one Jira project key")
	case len(projects) > maxProjectsPerCall:
		return nil, "", 0, service.Fail(400, "at most %d projects per call", maxProjectsPerCall)
	case len(extra) > maxJQLLen || strings.ContainsRune(extra, 0):
		return nil, "", 0, service.Fail(400, "jql is too long or invalid (at most %d characters)", maxJQLLen)
	case orderByRe.MatchString(extra):
		return nil, "", 0, service.Fail(400, "jql must be a filter only and must not contain ORDER BY (results are always ordered by creation time)")
	case in.Max < 0 || in.Max > maxPerCall:
		return nil, "", 0, service.Fail(400, "max must be between 1 and %d", maxPerCall)
	}
	max = in.Max
	if max == 0 {
		max = defaultPerCall
	}
	return projects, buildJQL(projects, extra, in.IncludeClosed), max, nil
}

// buildJQL project in (…) [AND (額外條件)] [AND statusCategory != Done] ORDER BY created ASC
func buildJQL(projects []string, extra string, includeClosed bool) string {
	q := make([]string, len(projects))
	for i, p := range projects {
		q[i] = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(p) + `"`
	}
	jql := "project in (" + strings.Join(q, ",") + ")"
	if extra != "" {
		jql += " AND (" + extra + ")"
	}
	if !includeClosed {
		jql += " AND statusCategory != Done"
	}
	return jql + " ORDER BY created ASC"
}

// ---- 閘門:每個組織一次一個、兩次之間至少隔一段時間 ----

// gateNow 閘門的時鐘(測試可換)
var gateNow = time.Now

type gateState struct {
	running bool
	last    time.Time
}

type gate struct {
	mu   sync.Mutex
	orgs map[string]*gateState
}

// gates 一個核心 service 一組閘門(同一個程式裡 REST 路由與 MCP 工具共用)
var gates sync.Map // *service.Service → *gate

func gateOf(s *service.Service) *gate {
	v, _ := gates.LoadOrStore(s, &gate{orgs: map[string]*gateState{}})
	return v.(*gate)
}

// enter 進場;已經有匯入在跑,或離上一次結束不到 gapBetweenImports,回 429。leave 要在結束時呼叫
func (g *gate) enter(org string) (leave func(), err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.orgs[org]
	if st == nil {
		st = &gateState{}
		g.orgs[org] = st
	}
	if st.running {
		return nil, service.Fail(429, "a Jira import is already running for this organization; wait for it to finish")
	}
	if wait := gapBetweenImports - gateNow().Sub(st.last); !st.last.IsZero() && wait > 0 {
		return nil, service.Fail(429, "imports from Jira are limited to one every %d seconds per organization; retry in %d seconds", int(gapBetweenImports/time.Second), int(wait/time.Second)+1)
	}
	st.running = true
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		st.running, st.last = false, gateNow()
	}, nil
}

// ---- 流程 ----

// requireAdminOn 讀 Jira(專案清單、匯入)的門檻:組織管理員,而且組織有開 development.jira。設定路由不看開關
func (s *svc) requireAdminOn(p *model.Principal, org string) error {
	if err := s.Svc.RequireOrgAdmin(p, org); err != nil {
		return err
	}
	return s.Svc.RequireFeature(org, featureJira)
}

// Projects 登入者(憑證本人)看得到的專案(組織管理員:會讀 Jira 的資料)
func (s *svc) Projects(ctx context.Context, p *model.Principal, org string, src orgcreds.TokenSource) ([]Project, error) {
	if err := s.requireAdminOn(p, org); err != nil {
		return nil, err
	}
	c, err := s.sessionFor(ctx, org, src)
	if err != nil {
		return nil, err
	}
	return c.projects(ctx)
}

// Import 匯入一頁(組織管理員;組織沒開 development.jira 就 403)。步驟:檢查參數 → 進閘門 → 讀 Jira 一頁 → 每筆讀留言與圖片 → 交給核心冪等寫入
func (s *svc) Import(ctx context.Context, p *model.Principal, org string, in ImportInput, src orgcreds.TokenSource) (*ImportResult, error) {
	if err := s.requireAdminOn(p, org); err != nil {
		return nil, err
	}
	projects, jql, max, err := checkInput(in)
	if err != nil {
		return nil, err
	}
	cur, err := decodeCursor(in.Cursor, jql)
	if err != nil {
		return nil, err
	}
	leave, err := gateOf(s.Svc).enter(org)
	if err != nil {
		return nil, err
	}
	defer leave()
	ctx, cancel := context.WithTimeout(ctx, importTimeout)
	defer cancel()

	c, err := s.sessionFor(ctx, org, src)
	if err != nil {
		return nil, err
	}
	pg, err := c.search(ctx, jql, max, cur)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{Fetched: len(pg.Issues)}
	if pg.Total >= 0 {
		t := pg.Total
		res.Total = &t
	}
	items, timedOut := s.collect(ctx, c, p, org, pg.Issues, res)
	if len(items) > 0 {
		r, err := s.Svc.ImportExternalIssues(p, org, items, service.ExternalImportOptions{CommentIDPrefix: CommentIDPrefix, DefaultAuthor: "Jira"})
		if err != nil {
			return nil, err
		}
		res.ExternalImportResult = *r
	} else {
		res.Org = org
	}
	res.TimedOut = timedOut
	if timedOut {
		res.NextCursor = in.Cursor // 同一頁再來一次
	} else {
		res.NextCursor = pg.Next
	}
	res.More = res.NextCursor != "" || timedOut
	s.Svc.Audit(p, "integration.jira.import", org, map[string]any{"projects": projects, "fetched": res.Fetched, "created": res.Created, "updated": res.Updated, "more": res.More})
	return res, nil
}

// collect 讀每一筆的留言與圖片,轉成 ExternalIssue。時間到了就停(timedOut),已處理的照常回傳
func (s *svc) collect(ctx context.Context, c *session, p *model.Principal, org string, issues []rawIssue, res *ImportResult) (items []service.ExternalIssue, timedOut bool) {
	at := &attacher{c: c, svc: s.Svc, p: p, org: org, base: c.root}
	defer func() { res.Images = at.images }()
	for _, is := range issues {
		if is.Key == "" {
			continue
		}
		comments, truncated, err := c.comments(ctx, is)
		if err == nil {
			var atts []att
			var ids []string
			if atts, ids, err = at.resolve(ctx, is.Fields.Attachment); err == nil {
				if truncated {
					res.Warnings = append(res.Warnings, fmt.Sprintf("%s: only the first %d comments were imported", is.Key, maxCommentsPerKey))
				}
				items = append(items, toExternal(c.root, is, comments, atts, ids))
				continue
			}
		}
		if ctx.Err() != nil {
			return items, true
		}
		res.FetchErrors = append(res.FetchErrors, FetchError{Key: is.Key, Error: errText(err)})
	}
	return items, false
}

// errText 給呼叫端看的錯誤文字(服務層的錯誤本來就是對外安全的句子;其他一律固定一句)
func errText(err error) string {
	var se *service.Error
	if errors.As(err, &se) {
		return se.Msg
	}
	return orgcreds.PublicMessage(err)
}

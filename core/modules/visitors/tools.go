package visitors

import (
	"context"
	"sort"
	"time"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// MCP 工具 site_visitors(只讀):網站的會員與訪客統計。和 REST 路由共用同一個讀取器(快取、重新整理節流),權限(組織成員)在讀取器裡檢查。
// 標 ReadOnly(OAuth 唯讀授權也能用);功能開關 monitoring.visitors。只給人用的連線(omx_ 或 OAuth 使用者):角色端點不掛模組工具,localOf 對角色身分另外擋一次。

// toolTimeout 一次工具呼叫的總時限(ToolCall 沒有 context)
const toolTimeout = 2 * time.Minute

// 工具輸出裡各清單最多幾筆(其餘只給總數,避免輸出過大)
const (
	toolHomePaths  = 10
	toolHomeStays  = 20
	toolIdleVisits = 15
)

const toolFeature = "monitoring.visitors"

func moduleTools() []module.ModuleTool {
	return []module.ModuleTool{{
		Name:  "site_visitors",
		Title: "Website visitors",
		Description: "Read the website's member and visitor statistics for this organization from the website's admin API: " +
			"member counts, the guest funnel (opened, player ready, played, failed, bots), per-lesson stats, login gates, " +
			"device and traffic sources, home-page paths and stays, login-page results, and recent visits that did not play. " +
			"Read-only. The data is cached for about a minute; refresh=true re-reads first. " +
			"An organization admin must first set the website URL and save an admin token in the organization's integration settings.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"range":   map[string]any{"type": "string", "description": "Time range, default 1d", "enum": siteRanges},
				"refresh": map[string]any{"type": "boolean", "description": "Re-read first"},
			},
			"required":             []string{},
			"additionalProperties": false,
		},
		ReadOnly: true,
		Feature:  toolFeature,
		Fn:       bindTool(siteVisitorsTool),
	}}
}

// bindTool 把工具實作接到模組的呼叫環境:確認是本機核心的人類身分,帶上總時限與這個 service 的讀取器
func bindTool(fn func(r toolReq) (any, error)) func(module.ToolCall) (any, error) {
	return func(c module.ToolCall) (any, error) {
		l, err := localOf(c.Backend)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), toolTimeout)
		defer cancel()
		return fn(toolReq{ctx: ctx, p: l.P, org: c.Org, args: mcp.Args{Raw: c.Args}, rd: readerOf(l.Svc)})
	}
}

// localOf 工具需要核心的 service(讀取器用呼叫者的 Principal 檢查權限)。只支援 *backend.Local(伺服器自己的 MCP 端點永遠是);
// 角色身分不能用(同 REST 路由只收人的 token)
func localOf(bk backend.Backend) (*backend.Local, error) {
	l, ok := bk.(*backend.Local)
	if !ok || l.Svc == nil || l.P == nil {
		return nil, service.Fail(501, "This tool is not available through this connection; use the omixor server's own MCP endpoint (/mcp or /mcp/org/{org}).")
	}
	if l.IsAgent() {
		return nil, service.Fail(403, "Agent credentials cannot use this tool; use a user token.")
	}
	return l, nil
}

// toolReq 一次工具呼叫:呼叫者、組織、參數、讀取器
type toolReq struct {
	ctx  context.Context
	p    *model.Principal
	org  string
	args mcp.Args
	rd   *reader
}

// toolGuest 工具輸出的訪客統計:長清單只給前幾筆,附上總數
type toolGuest struct {
	SiteGuestBreakdown
	HomePaths       []SitePathCount  `json:"homePaths"`
	HomeStays       []SiteHomeStay   `json:"homeStays"`
	IdleVisits      []SiteGuestVisit `json:"idleVisits"`
	HomeStaysTotal  int              `json:"homeStaysTotal"`
	IdleVisitsTotal int              `json:"idleVisitsTotal"`
}

type toolGate struct {
	Path  string `json:"path"`
	Views int    `json:"views"`
}

// toolOverview site_visitors 的輸出(同舊 console 的 MCP 工具:只列有紀錄的課,依訪客打開次數排序;登入門檻改成 path / views)
type toolOverview struct {
	Range       string           `json:"range"`
	Users       int              `json:"users"`
	ActiveUsers int              `json:"activeUsers"`
	Guests      int              `json:"guests"`
	Funnel      SiteFunnel       `json:"funnel"`
	Gates       []toolGate       `json:"gates"`
	Lessons     []SiteLessonStat `json:"lessons"`
	GuestStats  toolGuest        `json:"guestStats"`
	FetchedAt   model.Time       `json:"fetchedAt"`
	Stale       bool             `json:"stale"`
	RateLimited bool             `json:"rateLimited"`
	StaleReason string           `json:"staleReason,omitempty"`
}

func siteVisitorsTool(r toolReq) (any, error) {
	refresh, _ := r.args.Bool("refresh")
	v, err := r.rd.Overview(r.ctx, r.p, r.org, r.args.Str("range"), refresh)
	if err != nil {
		return nil, err
	}
	return toolOutput(v), nil
}

// toolOutput 把讀取器的結果整理成工具輸出
func toolOutput(v *View) toolOverview {
	gates := []toolGate{}
	for _, g := range v.Gates {
		gates = append(gates, toolGate{Path: g.Name, Views: g.Count})
	}
	lessons := []SiteLessonStat{}
	for _, l := range v.PlayerLessons {
		if l.GuestTracked+l.Learners+l.GuestBots > 0 {
			lessons = append(lessons, l)
		}
	}
	sort.SliceStable(lessons, func(i, j int) bool { return lessons[i].GuestTracked > lessons[j].GuestTracked })
	g := v.GuestStats
	return toolOverview{
		Range: v.Range, Users: v.Users, ActiveUsers: v.ActiveUsers, Guests: v.Guests, Funnel: v.Funnel, Gates: gates, Lessons: lessons,
		GuestStats: toolGuest{SiteGuestBreakdown: g, HomePaths: head(g.HomePaths, toolHomePaths), HomeStays: head(g.HomeStays, toolHomeStays),
			IdleVisits: head(g.IdleVisits, toolIdleVisits), HomeStaysTotal: len(g.HomeStays), IdleVisitsTotal: len(g.IdleVisits)},
		FetchedAt: v.FetchedAt, Stale: v.Stale, RateLimited: v.RateLimited, StaleReason: v.StaleReason,
	}
}

// head 最多前 n 個(不改原本的 slice;nil 回空 slice,JSON 輸出 [] 而不是 null)
func head[T any](l []T, n int) []T {
	if len(l) > n {
		l = l[:n]
	}
	return append([]T{}, l...)
}

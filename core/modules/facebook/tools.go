package facebook

import (
	"context"
	"time"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// MCP 工具(英文,給 LLM 看),功能開關 automation.facebook:
//
//	fb_pages        專頁清單(唯讀)
//	fb_posts        最近貼文與排程貼文,可附成效(唯讀)
//	fb_insights     專頁成效(唯讀)
//	fb_drafts       讀草稿(唯讀)
//	fb_draft_save   新增或修改草稿(寫入;只存草稿)
//
// 沒有任何發佈、排程、取消排程的工具:那些只存在於 REST 路由,而且只有組織管理員(見 publish.go)。
// 四個讀取工具標 ReadOnly(OAuth 唯讀授權也能用);fb_draft_save 不標 ReadOnly,也不在 OAuth 寫入白名單(model.OAuthWriteTools),
// 所以 OAuth 連線(唯讀或寫入)與角色端點都看不到也呼叫不到,只有 omx_ 使用者 token 能存草稿。
// 都走和 REST 路由同一份程式(app.*:權限、快取、重新整理節流都在裡面);角色身分另外在 localOf 擋一次。

// toolTimeout 一次工具呼叫的總時限(ToolCall 沒有 context)
const toolTimeout = 2 * time.Minute

func moduleTools() []module.ModuleTool {
	const setup = "An organization admin must first save the Page tokens credential in the organization's integration settings. "
	return []module.ModuleTool{
		{
			Name:  "fb_pages",
			Title: "Facebook Pages",
			Description: "List the Facebook Pages managed for this organization: id, name, category, URL, like count and follower count. Read-only. " + setup +
				"The data is cached for about a minute; refresh=true re-reads first.",
			Schema:   schemaObj(map[string]any{"refresh": pBool("Re-read the Page data from Facebook first")}),
			ReadOnly: true, Feature: FeatureKey, Fn: bindTool(pagesTool),
		},
		{
			Name:  "fb_posts",
			Title: "Facebook posts and performance",
			Description: "Recent posts (newest first) and scheduled posts of the managed Pages. Each post includes reactions, comments, shares, and total engagement; " +
				"with insights=true, adds reach, clicks, and reaction breakdown for the first 10 posts (metrics that Meta has deprecated or cannot return have status deprecated / unavailable). " +
				"Read-only. Data is cached for a few minutes; refresh=true re-reads first.",
			Schema: schemaObj(map[string]any{
				"page":      pStr("Page id or name; omitted means all managed Pages"),
				"limit":     pInt("Maximum recent posts per Page, default 10, max 50"),
				"insights":  pBool("Include per-post performance metrics, default true"),
				"scheduled": pBool("Include scheduled posts, default true"),
				"refresh":   pBool("Re-read from Facebook first"),
			}),
			ReadOnly: true, Feature: FeatureKey, Fn: bindTool(postsTool),
		},
		{
			Name:  "fb_insights",
			Title: "Facebook Page insights",
			Description: "Page performance: reach, views, post engagement, followers, and new followers, with period totals and a time series per period. " +
				"Metrics that Meta has deprecated or cannot return have status deprecated / unavailable and a null total. Read-only. Cached for about five minutes.",
			Schema: schemaObj(map[string]any{
				"page":    pStr("Page id or name; omitted means all managed Pages"),
				"period":  map[string]any{"type": "string", "description": "Period of each data point, default day", "enum": periods},
				"days":    pInt("Days to look back, default 28, 1-90"),
				"refresh": pBool("Re-read from Facebook first"),
			}),
			ReadOnly: true, Feature: FeatureKey, Fn: bindTool(insightsTool),
		},
		{
			Name:  "fb_drafts",
			Title: "Facebook drafts",
			Description: "With id, returns one post draft; without it, lists drafts (by default only unpublished ones, newest first). " +
				"A draft's state is draft, publishing, unconfirmed (Facebook did not confirm the outcome; a person must resolve it), scheduled or published; only state draft can be edited; scheduledAt is the suggested time for a draft and the Facebook publish time once scheduled. Read-only.",
			Schema: schemaObj(map[string]any{
				"id":     pStr("Draft id (a UUID)"),
				"status": map[string]any{"type": "string", "description": "draft, scheduled, published, or all; default draft", "enum": draftStates},
				"page":   pStr("Only drafts of this Page (id or name)"),
				"limit":  pInt("Maximum number of records, default 30"),
			}),
			ReadOnly: true, Feature: FeatureKey, Fn: bindTool(draftsTool),
		},
		{
			Name:  "fb_draft_save",
			Title: "Save a Facebook draft",
			Description: "Create or edit a Facebook post draft (without id it creates one). Only saves drafts and never publishes: publishing and scheduling can only be done by an organization admin " +
				"in the omixor web UI (AI Automation > Facebook). Only drafts in state draft can be edited (not publishing, unconfirmed, scheduled or published ones). The draft is attributed to the signed-in account. " + setup,
			Schema: schemaObj(map[string]any{
				"id":               pStr("Id of the draft to edit; omitted creates a new one"),
				"page":             pStr("Which Page to post to (id or name); when creating, defaults to the first managed Page"),
				"message":          pStr("Post content (plain text)"),
				"link":             pStr("Link to attach (http or https)"),
				"image_attachment": pStr("Id of an image already uploaded to this organization's attachments (like <32 hex>.png); empty string removes the image"),
				"proposed_time":    pStr("Suggested publish time (ISO 8601, for example 2026-11-20T20:00:00+08:00); only a suggestion, a person decides the actual schedule"),
				"source":           pStr("Where the draft came from, for example doc:DOC-3, task:T-5"),
			}),
			Feature: FeatureKey, Fn: bindTool(draftSaveTool),
		},
	}
}

// toolReq 一次工具呼叫:呼叫者、組織、參數、app
type toolReq struct {
	ctx  context.Context
	p    *model.Principal
	org  string
	args mcp.Args
	app  *app
}

// bindTool 把工具實作接到模組的呼叫環境:確認是本機核心的人類身分,帶上總時限
func bindTool(fn func(toolReq) (any, error)) func(module.ToolCall) (any, error) {
	return func(c module.ToolCall) (any, error) {
		l, err := localOf(c.Backend)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), toolTimeout)
		defer cancel()
		return fn(toolReq{ctx: ctx, p: l.P, org: c.Org, args: mcp.Args{Raw: c.Args}, app: appOf(l.Svc)})
	}
}

// localOf 工具需要核心的 service(用呼叫者的 Principal 檢查權限)。只支援 *backend.Local;角色身分不能用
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

func flagOf(a mcp.Args, k string, def bool) bool {
	if b, ok := a.Bool(k); ok {
		return b
	}
	return def
}

func pagesTool(r toolReq) (any, error) {
	return r.app.Pages(r.ctx, r.p, r.org, flagOf(r.args, "refresh", false))
}

func postsTool(r toolReq) (any, error) {
	q := PostsQuery{Page: r.args.Str("page"), Insights: flagOf(r.args, "insights", true), Scheduled: flagOf(r.args, "scheduled", true), Refresh: flagOf(r.args, "refresh", false)}
	q.Limit, _ = r.args.Int("limit")
	return r.app.Posts(r.ctx, r.p, r.org, q)
}

func insightsTool(r toolReq) (any, error) {
	q := InsightsQuery{Page: r.args.Str("page"), Period: r.args.Str("period"), Refresh: flagOf(r.args, "refresh", false)}
	q.Days, _ = r.args.Int("days")
	return r.app.Insights(r.ctx, r.p, r.org, q)
}

func draftsTool(r toolReq) (any, error) {
	if id := r.args.Str("id"); id != "" {
		return r.app.GetDraft(r.ctx, r.p, r.org, id)
	}
	state := r.args.Str("status")
	if state == "" {
		state = stateDraft
	}
	q := DraftQuery{State: state, Page: r.args.Str("page")}
	q.Limit, _ = r.args.Int("limit")
	return r.app.ListDrafts(r.ctx, r.p, r.org, q)
}

// savedDraft fb_draft_save 的輸出:草稿加上一句提醒
type savedDraft struct {
	*Draft
	Note string `json:"note"`
}

func draftSaveTool(r toolReq) (any, error) {
	in := DraftInput{ID: r.args.Str("id"), Page: r.args.Opt("page"), Link: r.args.Opt("link"), ProposedTime: r.args.Opt("proposed_time"), Source: r.args.Opt("source")}
	if v, ok := r.args.RawString("message"); ok {
		in.Message = &v
	}
	if v, ok := r.args.RawString("image_attachment"); ok {
		in.ImageAttachment = &v
	}
	d, err := r.app.SaveDraft(r.ctx, r.p, r.org, in)
	if err != nil {
		return nil, err
	}
	return savedDraft{Draft: d, Note: "Saved as a draft only. An organization admin must publish or schedule it in the omixor web UI under AI Automation > Facebook."}, nil
}

func schemaObj(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

func pStr(desc string) map[string]any  { return map[string]any{"type": "string", "description": desc} }
func pBool(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
func pInt(desc string) map[string]any  { return map[string]any{"type": "integer", "description": desc} }

package jira

import (
	"context"
	"time"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// MCP 工具(英文,給 LLM 看):
//
//	jira_projects  列出組織的 Jira 憑證看得到的專案(唯讀;組織管理員)
//	jira_import    匯入一頁 Jira Issue 到組織的 Issue(寫入;組織管理員)
//
// 都走和 REST 路由同一份程式(svc.Projects、svc.Import:權限、閘門、上限都在裡面),功能開關 development.jira。
// 只給人用的連線:角色端點不掛模組工具,localOf 對角色身分另外擋一次。
// jira_import 沒標 ReadOnly:OAuth 唯讀授權看不到也呼叫不到,模組工具也不在 OAuth 寫入白名單,所以只有 omx_ 使用者 token 能用。
// jira_projects 標 ReadOnly(沒有寫入副作用),但呼叫時仍要求組織管理員。輸出有上限(錯誤與警告各最多 toolListCap 筆、專案最多 toolProjectsCap 個)

const (
	featureJira     = "development.jira"
	toolListCap     = 20
	toolProjectsCap = 200
)

func moduleTools() []module.ModuleTool {
	return []module.ModuleTool{
		{
			Name:  "jira_projects",
			Title: "List Jira projects",
			Description: "List the Jira projects that the organization's saved Jira credential can see (key and name), so you can pick project keys for jira_import. " +
				"Read-only; requires an organization admin. Fails if an org admin has not set the Jira URL and credential in the organization settings.",
			Schema:   schemaObj(map[string]any{}),
			ReadOnly: true,
			Feature:  featureJira,
			Fn:       bindTool(projectsTool),
		},
		{
			Name:  "jira_import",
			Title: "Import Jira issues",
			Description: "Import one page of Jira issues (with comments and image attachments) into this organization's issues. Requires an organization admin. " +
				"Idempotent: an issue already imported (matched by its Jira URL) is updated or skipped, comments that people added in omixor are kept. " +
				"At most 100 issues per call; if the result has more=true, call again with the same arguments plus cursor=nextCursor. " +
				"Calls are limited to one at a time and one every 10 seconds per organization (429 otherwise). Only reads Jira, never changes it.",
			Schema: schemaObj(map[string]any{
				"projects":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Jira project keys to import, e.g. [\"EDU\"] (1 to 20; use jira_projects to list them)"},
				"jql":           pStr("Optional extra JQL filter ANDed with the projects, e.g. labels = backend. Must not contain ORDER BY (results are ordered by creation time)"),
				"includeClosed": pBool("Also import issues whose status category is Done (they are imported as closed). Default false: only unfinished issues"),
				"max":           pInt("Issues to import in this call, 1 to 100 (default 50)"),
				"cursor":        pStr("The nextCursor returned by the previous call with the same projects, jql and includeClosed"),
			}, "projects"),
			Feature: featureJira,
			Fn:      bindTool(importTool),
		},
	}
}

type toolReq struct {
	ctx  context.Context
	p    *model.Principal
	org  string
	args mcp.Args
	s    *svc
}

// bindTool 把工具實作接到模組的呼叫環境:確認是本機核心的人類身分,帶上總時限
func bindTool(fn func(toolReq) (any, error)) func(module.ToolCall) (any, error) {
	return func(c module.ToolCall) (any, error) {
		l, err := localOf(c.Backend)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), importTimeout+20*time.Second)
		defer cancel()
		return fn(toolReq{ctx: ctx, p: l.P, org: c.Org, args: mcp.Args{Raw: c.Args}, s: newSvc(l.Svc)})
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

func projectsTool(r toolReq) (any, error) {
	list, err := r.s.Projects(r.ctx, r.p, r.org, r.s.source())
	if err != nil {
		return nil, err
	}
	out := map[string]any{"total": len(list), "projects": head(list, toolProjectsCap)}
	if len(list) > toolProjectsCap {
		out["truncated"] = true
	}
	return out, nil
}

func importTool(r toolReq) (any, error) {
	in := ImportInput{JQL: r.args.Str("jql"), Cursor: r.args.Str("cursor")}
	in.Projects, _ = r.args.Strings("projects")
	in.IncludeClosed, _ = r.args.Bool("includeClosed")
	if n, ok := r.args.Int("max"); ok {
		in.Max = n
	}
	res, err := r.s.Import(r.ctx, r.p, r.org, in, r.s.source())
	if err != nil {
		return nil, err
	}
	res.Errors = head(res.Errors, toolListCap)
	res.FetchErrors = head(res.FetchErrors, toolListCap)
	res.Warnings = head(res.Warnings, toolListCap)
	return res, nil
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

// head 最多前 n 個(不改原本的 slice;nil 回 nil,JSON 的 omitempty 會省略)
func head[T any](l []T, n int) []T {
	if len(l) > n {
		l = l[:n]
	}
	return l
}

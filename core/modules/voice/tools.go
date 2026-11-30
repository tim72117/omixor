package voice

import (
	"context"
	"encoding/json"
	"time"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// MCP 工具(英文,給 LLM 看):
//
//	voice_jobs    列出旁白工作,或用 id 看一個工作(唯讀;組織成員)
//	voice_submit  送出一個工作(寫入;組織管理員)
//
// 沒有發佈工具,而且不能有:發佈只能由網頁登入的人按(見 publish.go)。
// voice_submit 沒標 ReadOnly:OAuth 唯讀授權看不到也呼叫不到,模組工具也不在 OAuth 寫入白名單,所以只有 omx_ 使用者 token 能用。
// 只給人用的連線:角色端點不掛模組工具,localOf 對角色身分另外擋一次。功能開關 pipelines.voice。

const (
	toolTimeout   = 30 * time.Second
	toolJobsCap   = 20
	toolDiffCap   = 4000 // 詳情裡每個檔案的 diff 最多幾個字元
	toolLogCap    = 4000
	toolAudioCap  = 50
	toolDetailMsg = "A person auditions the audio and publishes in the web UI (CI/CD > Narration Publish); there is no tool for publishing."
)

func moduleTools() []module.ModuleTool {
	return []module.ModuleTool{
		{
			Name:  "voice_jobs",
			Title: "Narration jobs",
			Description: "List narration (voice) generation jobs of this organization, newest first (at most 20), or pass id to read one job in detail " +
				"(changed files with a trimmed diff, audio clips, the agent's log). Job states: queued, running, review (waiting for a person to audition and publish), " +
				"published, cancelled, failed. Read-only. Jobs are run by the local narration agent program on a developer machine, not by the server.",
			Schema: schemaObj(map[string]any{
				"id":    pStr("Job id (UUID) to read in detail"),
				"state": map[string]any{"type": "string", "description": "Only list jobs in this state", "enum": allStates},
			}),
			ReadOnly: true,
			Feature:  featureVoice,
			Fn:       bindTool(jobsTool),
		},
		{
			Name:  "voice_submit",
			Title: "Submit a narration job",
			Description: "Queue a narration job for the local narration agent: kind=batch submits the missing narration of one script file to the speech batch API, " +
				"kind=collect collects finished batch results. script is the repo-relative path of the .voice.json file, for example web/src/content/live/launch/2.1.voice.json. " +
				"script may be omitted when kind=collect, or for a batch of every script (options {\"all\": true}). " +
				"Requires an organization admin. The agent picks the job up, and when it finishes the job waits in state review. " +
				"A person must audition it and publish it in the web UI; this tool cannot publish. At most 50 jobs may be queued per organization.",
			Schema: schemaObj(map[string]any{
				"kind":    map[string]any{"type": "string", "description": "batch (default) or collect", "enum": allKinds},
				"script":  pStr("Repo-relative path ending in .voice.json (letters, digits, _ . - and / only)"),
				"options": map[string]any{"type": "object", "description": "Optional settings for the agent, at most 8 KiB of JSON, for example {\"limit\": 5}"},
			}),
			Feature: featureVoice,
			Fn:      bindTool(submitTool),
		},
	}
}

type toolReq struct {
	ctx  context.Context
	p    *model.Principal
	org  string
	args mcp.Args
	v    *svc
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
		return fn(toolReq{ctx: ctx, p: l.P, org: c.Org, args: mcp.Args{Raw: c.Args}, v: svcOf(l.Svc)})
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

func jobsTool(r toolReq) (any, error) {
	if id := r.args.Str("id"); id != "" {
		d, err := r.v.Detail(r.ctx, r.p, r.org, id)
		if err != nil {
			return nil, err
		}
		return trimDetail(d), nil
	}
	var states []string
	if s := r.args.Str("state"); s != "" {
		states = []string{s}
	}
	list, err := r.v.List(r.ctx, r.p, r.org, states)
	if err != nil {
		return nil, err
	}
	return map[string]any{"jobs": head(list, toolJobsCap), "total": len(list), "note": toolDetailMsg}, nil
}

func submitTool(r toolReq) (any, error) {
	in := EnqueueInput{Kind: r.args.Str("kind"), Script: r.args.Str("script")}
	if in.Kind == "" {
		in.Kind = kindBatch
	}
	if m, ok := r.args.Raw["options"]; ok && m != nil {
		b, err := json.Marshal(m)
		if err != nil {
			return nil, service.Fail(400, "options must be a JSON object")
		}
		in.Options = b
	}
	j, err := r.v.Enqueue(r.ctx, r.p, r.org, in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"job": j, "note": "Queued. The local narration agent picks it up; when it finishes the job waits in state review. " + toolDetailMsg}, nil
}

// trimDetail 給 LLM 的詳情:diff、紀錄與音檔清單都截短(完整內容在網頁畫面)
func trimDetail(d *JobDetail) *JobDetail {
	out := *d
	out.Files = make([]DetailFile, len(d.Files))
	for i, f := range d.Files {
		if r := []rune(f.Diff); len(r) > toolDiffCap {
			f.Diff, f.DiffTruncated = string(r[:toolDiffCap]), true
		}
		out.Files[i] = f
	}
	if r := []rune(d.Log); len(r) > toolLogCap {
		out.Log = string(r[len(r)-toolLogCap:]) // 紀錄留尾端(失敗原因通常在最後)
	}
	out.Audio = head(d.Audio, toolAudioCap)
	return &out
}

func schemaObj(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

func pStr(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

// head 最多前 n 個(不改原本的 slice;nil 回空 slice)
func head[T any](l []T, n int) []T {
	if len(l) > n {
		l = l[:n]
	}
	return append([]T{}, l...)
}

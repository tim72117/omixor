package integrations

import (
	"context"
	"strings"
	"sync"
	"time"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// MCP 工具(只讀):GitHub(github*)、GitLab(gitlab*)、GCP(gcp*)。
//
// 工具直接呼叫三個讀取器(github_reader.go、gitlab_reader.go、gcp_api.go),和 REST 路由是同一份程式與同一份快取、節流:
// 權限(組織成員、只讀追蹤清單裡的 repo / 專案 / 服務)全在讀取器裡檢查,工具只負責參數、預設值與輸出的整理。
//
// 規格表(toolSpecs)一個工具一筆;tools_github.go、tools_gitlab.go、tools_gcp.go 各自提供自己平台的那幾筆。
// 全部標 ReadOnly(OAuth 唯讀授權也能用);功能開關:github、gitlab 屬於 development.repos,gcp 屬於 infrastructure.gcp。
// 只給人用的連線(omx_ 或 OAuth 使用者);角色端點不掛模組工具,而且 localOf 對角色身分另外擋一次。

// toolTimeout 一次工具呼叫的總時限(ToolCall 沒有 context;讀取器各自還有上游逾時)
const toolTimeout = 2 * time.Minute

// readers 一個核心 service 對應的三個讀取器。快取與重新整理節流都在讀取器裡,
// 所以 API 路由與 MCP 工具共用同一組(readersOf)
type readers struct {
	gh  *githubReader
	gl  *gitlabReader
	gcp *gcpReader
}

var readerSets sync.Map // *service.Service → *readers

func newReaders(svc *Service) *readers {
	return &readers{gh: newGitHubReader(svc.githubDeps()), gl: newGitLabReader(svc.gitlabDeps()), gcp: newGCPReader(svc.gcpDeps())}
}

// installReaders 建立 API 路由時呼叫:為這個 service 建一組讀取器並登記(取代舊的),路由與工具都用它
func installReaders(s *service.Service) *readers {
	rs := newReaders(For(s))
	readerSets.Store(s, rs)
	return rs
}

// readersOf 這個 service 的讀取器;還沒建過(沒有經過路由建立,例如只掛 MCP 端點的測試)就現建一組
func readersOf(s *service.Service) *readers {
	if v, ok := readerSets.Load(s); ok {
		return v.(*readers)
	}
	v, _ := readerSets.LoadOrStore(s, newReaders(For(s)))
	return v.(*readers)
}

// toolReq 一次工具呼叫:呼叫者、組織、參數、讀取器
type toolReq struct {
	ctx  context.Context
	p    *model.Principal
	org  string
	args mcp.Args
	rs   *readers
}

type toolFn func(r toolReq) (any, error)

// toolSpec 一個工具的規格(英文,給 LLM 看)與實作
type toolSpec struct {
	name, title, desc string
	feature           string
	schema            map[string]any
	fn                toolFn
}

const (
	featureRepos = "development.repos"
	featureGCP   = "infrastructure.gcp"
)

// moduleTools 全部工具(順序就是 tools/list 的順序)
func moduleTools() []module.ModuleTool {
	var specs []toolSpec
	specs = append(specs, githubToolSpecs()...)
	specs = append(specs, gitlabToolSpecs()...)
	specs = append(specs, gcpToolSpecs()...)
	out := make([]module.ModuleTool, len(specs))
	for i, s := range specs {
		out[i] = module.ModuleTool{Name: s.name, Title: s.title, Description: s.desc, Schema: s.schema,
			ReadOnly: true, Feature: s.feature, Fn: bindTool(s.fn)}
	}
	return out
}

// bindTool 把工具實作接到模組的呼叫環境:確認是本機核心的人類身分,帶上總時限與這個 service 的讀取器
func bindTool(fn toolFn) func(module.ToolCall) (any, error) {
	return func(c module.ToolCall) (any, error) {
		l, err := localOf(c.Backend)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), toolTimeout)
		defer cancel()
		return fn(toolReq{ctx: ctx, p: l.P, org: c.Org, args: mcp.Args{Raw: c.Args}, rs: readersOf(l.Svc)})
	}
}

// localOf 工具需要核心的 service(讀取器用呼叫者的 Principal 檢查權限)。
// 只支援 *backend.Local(伺服器自己的 MCP 端點永遠是);*backend.Remote(用戶端連到別台 server)直接回清楚的錯誤,
// 不轉成 REST 呼叫:那會多一套參數與輸出的轉換,而掛模組工具的核心端點本來就跑在 server 上,Remote 不會走到這裡。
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

// ---- 規格與參數的共用輔助 ----

func schemaObj(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

func pStr(desc string) map[string]any  { return map[string]any{"type": "string", "description": desc} }
func pBool(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
func pInt(desc string) map[string]any  { return map[string]any{"type": "integer", "description": desc} }
func pEnum(desc string, v ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": v}
}

// intArg 整數參數:沒給用 def,給了夾在 [lo, hi]
func intArg(a mcp.Args, key string, def, lo, hi int) int {
	n, ok := a.Int(key)
	if !ok {
		return def
	}
	return min(hi, max(lo, n))
}

// head 最多前 n 個(不改原本的 slice;nil 回空 slice,JSON 輸出 [] 而不是 null)
func head[T any](l []T, n int) []T {
	if len(l) > n {
		l = l[:n]
	}
	return append([]T{}, l...)
}

// soleOf 沒給 repo / 專案參數時的預設:追蹤清單剛好一個就用它,否則回英文提示(列出清單)
func soleOf(list []string, what, setting string) (string, error) {
	switch len(list) {
	case 1:
		return list[0], nil
	case 0:
		return "", service.Fail(400, "No %s is tracked for this organization; ask an organization admin to add one in the %s settings.", what, setting)
	}
	return "", service.Fail(400, "Give %s; tracked: %s", what, strings.Join(list, ", "))
}

// resolveTracked 工具的 repo / 專案參數:沒給且只追蹤一個就用它;給了交給 pick(換成追蹤清單裡的寫法,不在清單 403)
func resolveTracked(raw string, tracked []string, what, setting string, pick func(string) (string, error)) (string, error) {
	if raw == "" {
		return soleOf(tracked, what, setting)
	}
	return pick(raw)
}

// resolveIfGiven 選填的 repo / 專案參數(概況工具只看其中一個):沒給回空字串,給了才解析
func resolveIfGiven(raw string, resolve func(string) (string, error)) (string, error) {
	if raw == "" {
		return "", nil
	}
	return resolve(raw)
}

// positiveArg 必填的正整數參數(id、編號)
func positiveArg(a mcp.Args, key string) (int, error) {
	n, err := a.RequireInt(key)
	if err != nil {
		return 0, err
	}
	if n <= 0 {
		return 0, service.Fail(400, "%s must be a positive integer", key)
	}
	return n, nil
}

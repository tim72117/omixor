package mcp

import (
	"omixor-core/module"
	"omixor-core/service"
)

// 選用模組(core/module)提供的 MCP 工具。管理端點(/mcp/org/{org})與統一入口(/mcp)在建立時呼叫 ModuleTools,
// 把「這次編譯有編進來的模組」的工具和 cfg.Tools 一起掛上去(沒編進來的模組,工具就不在 tools/list)。
// 角色端點(/mcp/agent)與執行者端點不掛模組工具。
//
// 授權:預設最嚴。額外掛上來的工具在 OAuth 連線一律不開放,唯一的例外是模組明確標 ReadOnly 的工具(IsReadOnlyTool);
// 寫入型的模組工具不在 OAuthWriteTools / OAuthAdminTools,所以只有 omx_ 使用者 token 能呼叫。

// IsReadOnlyTool 唯讀授權(OAuth mcp:read)可不可以用這個工具:登記為 ReadOnly 的核心工具(ReadOnlyTools),
// 或這次編譯有編進來、而且模組明確標 ReadOnly 的模組工具。
// 模組在 init() 註冊,晚於本套件的變數初始化,所以模組工具每次現查,不併進 ReadOnlyTools(那份是固定名單,有測試釘住)
func IsReadOnlyTool(name string) bool {
	if ReadOnlyTools[name] {
		return true
	}
	t, ok := module.ToolByName(name)
	return ok && t.ReadOnly
}

// ModuleTools 已編進來的模組的工具,轉成可以 Server.Add 的 Tool(規格用 ToolDef;實作先確認組織有開這個功能)。
//
// 同名的以宿主為準:taken 是端點上宿主自己提供的工具(cfg.Tools、HostTools),模組工具和它們同名就略過(宿主贏),
// 不會讓 Server.Add 因為名稱重複 panic。例:console 還保有自己的 github、gcp 工具(在統一入口當宿主工具),
// 同一個執行檔也編進了 integrations 模組時,入口上只有 console 的那一份,行為和沒編進模組時完全一樣
func ModuleTools(taken ...[]Tool) []Tool {
	names := map[string]bool{}
	for _, l := range taken {
		for _, t := range l {
			n, _ := t.Def["name"].(string)
			names[n] = true
		}
	}
	var out []Tool
	for _, t := range module.Tools() {
		if names[t.Name] {
			continue
		}
		out = append(out, Tool{Def: ToolDef(t.Name, t.Title, t.Description, t.ReadOnly, t.Schema), Fn: moduleToolFn(t)})
	}
	return out
}

func moduleToolFn(t module.ModuleTool) ToolFunc {
	return func(c *Call) (any, error) {
		e := env(c)
		e.Lock()
		defer e.Unlock()
		bk, org := e.Backend(), e.Org()
		if t.Feature != "" {
			if err := requireFeature(bk, org, t.Feature); err != nil {
				return nil, err
			}
		}
		out, err := t.Fn(module.ToolCall{Org: org, Backend: bk, Args: c.Args.Raw})
		if err != nil {
			return nil, terr(err)
		}
		return out, nil
	}
}

// requireFeature 組織把這個功能關掉(或系統層沒開放)就拒絕;查不到設定時回該錯誤
func requireFeature(bk interface {
	GetSystemSettings(org string) (*service.SystemSettingsView, error)
}, org, key string) error {
	v, err := bk.GetSystemSettings(org)
	if err != nil {
		return terr(err)
	}
	for _, f := range v.Features {
		if f.Key == key {
			if f.Enabled {
				return nil
			}
			break
		}
	}
	return ToolError{Status: 403, Message: service.FeatureOffMessage(key)}
}

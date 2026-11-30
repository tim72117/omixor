package office

import (
	"context"
	"errors"
	"time"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/module"
	"omixor-core/service"
)

// MCP 工具(規格一律英文,給 LLM 看):
//
//	office_move   下命令(寫入:只有 omx_ 使用者 token 能呼叫;OAuth 唯讀授權與角色憑證不行)
//	office_state  看辦公室狀態與地點(唯讀,OAuth 唯讀授權也能用)
//
// 工具對的是「這次呼叫的組織」的 Hub(管理端點取自路徑、統一入口取自 org 參數,核心已確認呼叫者是成員;這裡再確認一次)。

func tools() []module.ModuleTool {
	return []module.ModuleTool{
		{
			Name: "office_move", Title: "Virtual office: move agents",
			Description: "Commands agents in the 3D virtual office of this organization to move. The backend only issues the command; the open viewer " +
				"(the office page opened from the omixor UI) does the pathfinding and walking, then reports back on arrival. " +
				"action: goto walks to a place (or next to an agent), find goes to look for an agent, return goes back to the agent's own seat, stop halts; " +
				"or give only text (for example \"engineer go to meeting\", \"ceo find narrator\", \"all return to seats\"; separate several commands with ; and they are split into separate commands). " +
				"Agents and places are validated first and an invalid one returns an error. " +
				"With no viewer connected the command status is no_viewer (it is not executed and is not sent later). " +
				"With wait set to a number of seconds, the call waits until all commands have arrived (or failed, been superseded, or timed out) before returning. " +
				"Use office_state to look up agent ids and place ids. " +
				"Command statuses: pending (not yet sent), delivered (reached the viewer), running (walking), arrived, done (stop completed), partial (partly failed), failed, superseded (replaced by a newer command), no_viewer.",
			Schema: schemaObj(map[string]any{
				"action": map[string]any{"type": "string", "description": "goto, find, return or stop (not needed when text is given)", "enum": []string{"goto", "find", "return", "stop"}},
				"agents": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
					"description": "Array of agent ids (for example [\"engineer\",\"ceo\"]); localized names or aliases are also accepted, and [\"all\"] means every agent"},
				"target": pStr("goto: a place id (for example meeting, pantry, lounge, seat_ceo, zone_engineer) or an agent id (same as find); find: an agent id. Not used by return or stop"),
				"text":   pStr("A natural-language command (English or Chinese); when given, do not also give action / agents / target"),
				"wait":   pInt("Seconds to wait for arrival, 0-120, default 0 (do not wait; return the command id and status immediately)"),
			}),
			Fn: officeMove,
		},
		{
			Name: "office_state", Title: "Virtual office: state", ReadOnly: true,
			Description: "Current state of the 3D virtual office of this organization: the connected viewers (which one is the primary viewer), each agent's last reported position, " +
				"state (idle, walking, waiting, arrived), whether it is seated and its current place, the recent commands and each agent's command status, " +
				"plus the available place ids and names. Read-only.",
			Schema: schemaObj(map[string]any{
				"command": pStr("Show only the status of this command id"),
				"limit":   pInt("Maximum number of recent commands to list, default 20, max 200"),
			}),
			Fn: officeState,
		},
	}
}

func schemaObj(props map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": props, "required": []string{}, "additionalProperties": false}
}
func pStr(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func pInt(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }

// hubOf 呼叫者的身分與這個組織的 Hub。只支援本機核心(*backend.Local)的人類身分:
// 辦公室是單行程外掛,Hub 在這個行程的記憶體裡;角色憑證不能用(同 REST 路由只收人的 token)
func hubOf(c module.ToolCall) (*Hub, error) {
	l, ok := c.Backend.(*backend.Local)
	if !ok || l.Svc == nil || l.P == nil {
		return nil, service.Fail(501, "This tool is not available through this connection; use the omixor server's own MCP endpoint (/mcp or /mcp/org/{org}).")
	}
	if l.IsAgent() {
		return nil, service.Fail(403, "Agent credentials cannot use this tool; use a user token.")
	}
	if err := l.Svc.RequireViewer(l.P, c.Org); err != nil {
		return nil, err
	}
	return registryOf(l.Svc).hub(c.Org), nil
}

// toolError Hub 的錯誤 → 給 LLM 的英文錯誤(參數不合法原樣說明、資料不可用說明原因;其他只回通用訊息,細節不外流)
func toolError(err error) error {
	e := httpError(err)
	var se *service.Error
	if errors.As(e, &se) {
		return e
	}
	return service.Fail(500, "The virtual office failed to process the request.")
}

func officeMove(c module.ToolCall) (any, error) {
	hub, err := hubOf(c)
	if err != nil {
		return nil, err
	}
	args := map[string]any{}
	for _, k := range []string{"text", "action", "agents", "target"} {
		if v, ok := c.Args[k]; ok {
			args[k] = v
		}
	}
	var wait time.Duration
	if _, ok := c.Args["wait"]; ok {
		n, ok := mcp.Args{Raw: c.Args}.Int("wait")
		if !ok || n < 0 || n > maxWaitSeconds {
			return nil, service.Fail(400, "wait must be a number of seconds from 0 to %d", maxWaitSeconds)
		}
		wait = time.Duration(n) * time.Second
	}
	out, err := hub.Move(context.Background(), args, wait)
	if err != nil {
		return nil, toolError(err)
	}
	return out, nil
}

func officeState(c module.ToolCall) (any, error) {
	hub, err := hubOf(c)
	if err != nil {
		return nil, err
	}
	a := mcp.Args{Raw: c.Args}
	if id := a.Str("command"); id != "" {
		cmd := hub.Command(id)
		if cmd == nil {
			return nil, service.Fail(404, "Command %s not found (only the latest %d are kept)", id, defaultKeepHistory)
		}
		return cmd, nil
	}
	limit, ok := a.Int("limit")
	if !ok {
		limit = 20
	}
	if limit < 1 || limit > 200 {
		return nil, service.Fail(400, "limit must be 1-200")
	}
	return hub.Snapshot(limit), nil
}

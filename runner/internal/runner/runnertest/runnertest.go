// Package runnertest 是自動執行(core/runner)的測試用假 Claude:不會真的呼叫 claude,
// 記下每次的參數、提示詞與 MCP 設定檔(含權限),並照 Do 決定結果。給 runner 本身與宿主(例如 console)的測試共用。
package runnertest

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"

	"omixor-core/claude"
)

// Claude 假的 Claude(給測試用,取代 claude.Run):記下每次的參數與 MCP 設定檔,照 do 決定結果(不會真的呼叫 claude)
type Claude struct {
	mu      sync.Mutex
	Opts    []claude.Options
	Prompts []string
	CfgPath string
	CfgMode os.FileMode
	Cfg     map[string]any
	Secret  string
	DirOK   bool                               // 執行當下 Dir 存在
	Events  func(secret string) []claude.Event // 額外送出的 stream 事件(執行日誌的測試用)
	// preamble 開頭送出的事件;nil = 正常的 omixor 已連上、角色呼叫了一個 omixor 工具
	Preamble func() []claude.Event
	Do       func(ctx context.Context, secret string) (*claude.Result, error)
}

func (f *Claude) Run(ctx context.Context, prompt string, o claude.Options, onEvent func(claude.Event)) (*claude.Result, error) {
	f.mu.Lock()
	f.Opts = append(f.Opts, o)
	f.Prompts = append(f.Prompts, prompt)
	if i := slices.Index(o.ExtraArgs, "--mcp-config"); i >= 0 && i+1 < len(o.ExtraArgs) {
		f.CfgPath = o.ExtraArgs[i+1]
		if st, err := os.Stat(f.CfgPath); err == nil {
			f.CfgMode = st.Mode().Perm()
		}
		b, _ := os.ReadFile(f.CfgPath)
		_ = json.Unmarshal(b, &f.Cfg)
		srv, _ := f.Cfg["mcpServers"].(map[string]any)["omixor"].(map[string]any)
		auth, _ := srv["headers"].(map[string]any)["Authorization"].(string)
		if _, cred, ok := strings.Cut(strings.TrimPrefix(auth, "Bearer "), ":"); ok {
			f.Secret = cred
		}
	}
	if st, err := os.Stat(o.Dir); err == nil && st.IsDir() {
		f.DirOK = true
	}
	secret := f.Secret
	f.mu.Unlock()
	if onEvent != nil {
		pre := f.Preamble
		if pre == nil {
			pre = func() []claude.Event { return MCPEvents("connected", true) }
		}
		for _, e := range pre() {
			onEvent(e)
		}
		ev := &claude.Assistant{}
		ev.Message.Content = []claude.Block{{Type: "text", Text: "處理中…"}}
		onEvent(ev)
		if f.Events != nil {
			for _, e := range f.Events(secret) {
				onEvent(e)
			}
		}
	}
	if f.Do != nil {
		return f.Do(ctx, secret)
	}
	return &claude.Result{Subtype: "success", Text: "已完成:整理好了", TotalCostUSD: 0.12}, nil
}

// NoEvents 不送開頭事件(事件完全由 events 決定)
func NoEvents() []claude.Event { return nil }

// MCPEvents 假的開頭事件:init 帶 omixor 的 MCP 狀態;withCall 為 true 再加一個 omixor 工具呼叫
func MCPEvents(status string, withCall bool) []claude.Event {
	evs := []claude.Event{&claude.Init{SessionID: "s1", Model: "m", MCPServers: []claude.MCPServer{{Name: "omixor", Status: status}}}}
	if withCall {
		as := &claude.Assistant{}
		as.Message.Content = []claude.Block{{Type: "tool_use", ID: "tu0", Name: "mcp__omixor__agent_context", Input: json.RawMessage(`{}`)}}
		evs = append(evs, as, ToolResult("tu0", "ok", false))
	}
	return evs
}

func ToolUse(id, name, input string) claude.Event {
	ev := &claude.Assistant{}
	ev.Message.Content = []claude.Block{{Type: "tool_use", ID: id, Name: name, Input: json.RawMessage(input)}}
	return ev
}

func ToolResult(id, text string, isErr bool) claude.Event {
	b, _ := json.Marshal([]claude.Block{{Type: "tool_result", ToolUseID: id, IsError: isErr, Content: json.RawMessage(mustJSON(text))}})
	u := &claude.User{}
	u.Message.Content = b
	return u
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// NumCalls 目前為止呼叫了幾次(執行緒安全;測試在背景執行時用,不要直接讀 Opts)
func (f *Claude) NumCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Opts)
}

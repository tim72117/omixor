package runner

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"omixor-core/claude"
	"omixor-core/model"
	"omixor-core/testutil"
	"omixor-runner/internal/runner/runnertest"
)

// 角色呼叫了工具但沒回報:日誌依序記下工具與結果、機密被遮、過長的結果被截斷、reportedBy=runner、伺服器確認的呼叫也在
func TestRunLogStreamMaskingAndRunnerFallback(t *testing.T) {
	f := &runnertest.Claude{Preamble: runnertest.NoEvents}
	r, h, _ := setup(t, f)
	f.Events = func(secret string) []claude.Event {
		init := &claude.Init{Model: "claude-x", SessionID: "s1", MCPServers: []claude.MCPServer{{Name: "omixor", Status: "connected"}}}
		return []claude.Event{
			init,
			runnertest.ToolUse("t1", "mcp__omixor__agent_context", `{"task":"T-1","token":"abcdef123456","note":"`+secret+`"}`),
			runnertest.ToolResult("t1", "角色設定… Authorization: Bearer "+secret, false),
			runnertest.ToolUse("t2", "mcp__omixor__issue_update", `{"id":"ISS-1"}`),
			runnertest.ToolResult("t2", strings.Repeat("長", 5000), true),
		}
	}
	f.Do = func(ctx context.Context, secret string) (*claude.Result, error) {
		r.RoleCallDone("o1", "T-1", "agent_context", nil)
		r.RoleCallDone("o1", "T-other", "agent_context", nil) // 別的任務不記
		r.RoleCallDone("o2", "T-1", "agent_context", nil)     // 別的組織不記
		return &claude.Result{Subtype: "success", Text: "完成", TotalCostUSD: 0.1}, nil
	}
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "日誌")
	r.Tick(bg, "o1")
	l := mustRunLog(t, r, tk.ID)
	var kinds, tools []string
	for _, e := range l.Entries {
		kinds = append(kinds, e.Kind)
		tools = append(tools, e.Tool)
	}
	if got := strings.Join(kinds, ","); got != "start,text,tool_call,tool_result,tool_call,tool_result,server_call,end" {
		t.Fatalf("項目順序不對:%s", got)
	}
	if tools[2] != "mcp__omixor__agent_context" || tools[3] != "mcp__omixor__agent_context" || tools[5] != "mcp__omixor__issue_update" {
		t.Fatalf("工具名稱不對:%v", tools)
	}
	if l.ReportedBy != ReportedByRunner || l.ToolCalls != 2 || l.ServerCalls != 1 || l.Model != "claude-x" || l.MCPStatus != "omixor:connected" || l.Outcome != "done" {
		t.Fatalf("摘要不對:%+v", l)
	}
	if l.Entries[3].Status != "ok" || l.Entries[5].Status != "error" || l.Entries[6].Status != "ok" {
		t.Fatalf("狀態不對:%+v", l.Entries)
	}
	if n := utf8.RuneCountInString(l.Entries[5].Text); n > runLogResultMax+1 {
		t.Fatalf("結果沒截斷:%d", n)
	}
	if n := utf8.RuneCountInString(l.Entries[2].Args); n > runLogArgsMax+1 {
		t.Fatalf("參數摘要沒截斷:%d", n)
	}
	raw := string(testutil.MustJSON(l))
	for _, bad := range []string{f.Secret, "abcdef123456"} {
		if strings.Contains(raw, bad) {
			t.Fatalf("日誌不能有機密 %q:%s", bad, raw)
		}
	}
	// 視圖與查詢
	hist := r.Status("o1").History[0]
	if hist.RunID != l.RunID || hist.ReportedBy != ReportedByRunner || hist.EntryCount != len(l.Entries) || hist.ToolCalls != 2 || hist.ServerCalls != 1 {
		t.Fatalf("執行紀錄的日誌摘要不對:%+v", hist)
	}
	if byRun, err := r.Log("o1", "", l.RunID); err != nil || byRun == nil || byRun.TaskID != tk.ID {
		t.Fatalf("用 runId 查:%v %v", byRun, err)
	}
	if none, err := r.Log("o1", "T-none", ""); err != nil || none != nil {
		t.Fatalf("查不到回 nil:%v %v", none, err)
	}
}

// 角色自己回報:reportedBy=role;工具呼叫數照算
func TestRunLogReportedByRole(t *testing.T) {
	f := &runnertest.Claude{Preamble: runnertest.NoEvents}
	r, h, _ := setup(t, f)
	f.Events = func(string) []claude.Event {
		return []claude.Event{runnertest.ToolUse("t1", "mcp__omixor__agent_task_report", `{"status":"done"}`)}
	}
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "自己回報")
	f.Do = func(ctx context.Context, secret string) (*claude.Result, error) {
		st, res := "done", "好了"
		_, err := h.Report("o1", tk.ID, reportOf(st, res))
		return &claude.Result{Subtype: "success", Text: "最後"}, err
	}
	r.Tick(bg, "o1")
	if l := mustRunLog(t, r, tk.ID); l.ReportedBy != ReportedByRole || l.ToolCalls != 1 {
		t.Fatalf("要是 role:%+v", l)
	}
}

// 項目數有上限:多的丟掉並標 truncated,結束項目一定留,工具呼叫數照算
func TestRunLogEntryCap(t *testing.T) {
	rc := newRecorder("o", model.Agent{ID: "a"}, model.AgentTask{ID: "T-1"}, time.Now(), "")
	for i := 0; i < runLogMaxEntries+100; i++ {
		rc.onEvent(runnertest.ToolUse(fmt.Sprint(i), "mcp__omixor__x", `{}`))
	}
	l := rc.finish(Record{Outcome: "done"}, ReportedByRunner)
	if len(l.Entries) != runLogMaxEntries || !l.Truncated || l.ToolCalls != runLogMaxEntries+100 || l.Entries[len(l.Entries)-1].Kind != LogEnd {
		t.Fatalf("上限不對:%d %v %d", len(l.Entries), l.Truncated, l.ToolCalls)
	}
}

// 每個組織只留最近 runLogKeep 筆,最新的在前;同 RunID 取代
func TestRunLogRetention(t *testing.T) {
	r, _, _ := setup(t, &runnertest.Claude{})
	const org = "o1"
	for i := 0; i < runLogKeep+5; i++ {
		l := RunLog{RunID: fmt.Sprintf("r%d", i), TaskID: "T-1", StartedAt: model.Time{Time: time.Now().Add(time.Duration(i) * time.Minute)}}
		if err := r.persistRunLog(org, l); err != nil {
			t.Fatal(err)
		}
	}
	f, _ := r.loadRunLogs(org)
	if len(f.Runs) != runLogKeep || f.Runs[0].RunID != fmt.Sprintf("r%d", runLogKeep+4) || f.Runs[runLogKeep-1].RunID != "r5" {
		t.Fatalf("保留不對:%d %s..%s", len(f.Runs), f.Runs[0].RunID, f.Runs[len(f.Runs)-1].RunID)
	}
	_ = r.persistRunLog(org, RunLog{RunID: "r5", TaskID: "T-9", StartedAt: f.Runs[runLogKeep-1].StartedAt})
	f, _ = r.loadRunLogs(org)
	if len(f.Runs) != runLogKeep || f.Runs[runLogKeep-1].TaskID != "T-9" {
		t.Fatal("同 RunID 要取代")
	}
}

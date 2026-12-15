package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/claude"
	"omixor-core/service"
	"omixor-core/testutil"
	"omixor-runner/internal/runner/runnertest"
)

var bg = context.Background()

// 只處理開了 autoRun 的角色;一次一筆
func TestOnlyAutoRunAgents(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	saveCfg(t, r, "triager", Config{AutoRun: false, Model: "haiku"})
	off := h.add("triager", "沒開自動執行")
	on := h.add("narrator", "開了自動執行")
	if !r.Tick(bg, "o1") {
		t.Fatal("要跑開了自動執行的那筆")
	}
	if r.Tick(bg, "o1") {
		t.Fatal("沒有其他可跑的了")
	}
	if len(f.Opts) != 1 {
		t.Fatalf("只該跑一次:%d", len(f.Opts))
	}
	if s := h.task(off.ID).Status; s != "queued" {
		t.Fatalf("沒開自動執行的角色不能領:%s", s)
	}
	if s := h.task(on.ID).Status; s != "done" {
		t.Fatalf("要回報 done:%s", s)
	}
}

// 有工作資料夾:檔案工具 + Bash、Dir、MCP 設定檔(600、執行完刪除)、成功回報 done、secret 不外流
func TestOptionsWithWorkdirAndSuccess(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, logs := setup(t, f)
	work := t.TempDir()
	saveCfg(t, r, "narrator", Config{AutoRun: true, Model: "sonnet", Effort: "high", Workdir: work, AllowBash: true, TimeoutMinutes: 10})
	approveRole(t, r, "narrator")
	tk := h.add("narrator", "寫旁白")
	if !r.Tick(bg, "o1") {
		t.Fatal("要跑")
	}
	o := f.Opts[0]
	if o.Model != "sonnet" || o.Effort != "high" || !o.Lean || !o.NoPersist || o.NoTools || o.Dir != realPath(work) || o.Bin != "/fake/bin/claude" {
		t.Fatalf("Options 不對:%+v", o)
	}
	if !slices.Equal(o.Tools, []string{"Read", "Glob", "Grep", "Edit", "Write", "Bash"}) {
		t.Fatalf("工具不對:%v", o.Tools)
	}
	// 檔案工具只放行工作資料夾底下:裸的 Read、Edit… 會讓整台電腦都讀寫得到
	if !slices.Equal(o.AllowedTools, []string{"mcp__omixor", "Read(./**)", "Edit(./**)", "Bash"}) {
		t.Fatalf("AllowedTools 不對:%v", o.AllowedTools)
	}
	if o.PermissionMode != "dontAsk" {
		t.Fatalf("規則以外要一律拒絕:%q", o.PermissionMode)
	}
	if !slices.Contains(o.Args("x"), "--strict-mcp-config") {
		t.Fatal("要帶 --strict-mcp-config")
	}
	if f.CfgMode != 0o600 {
		t.Fatalf("MCP 設定檔權限要 600:%o", f.CfgMode)
	}
	srv := f.Cfg["mcpServers"].(map[string]any)["omixor"].(map[string]any)
	if srv["type"] != "http" || !strings.HasSuffix(srv["url"].(string), "/mcp/agent") {
		t.Fatalf("MCP 設定不對:%v", srv)
	}
	auth := srv["headers"].(map[string]any)["Authorization"].(string)
	if !strings.HasPrefix(auth, "Bearer narrator:") || f.Secret == "" {
		t.Fatalf("Authorization 不對:%q", auth)
	}
	if _, err := os.Stat(f.CfgPath); !isNotExist(err) {
		t.Fatal("執行完要刪掉 MCP 設定檔")
	}
	if _, err := os.Stat(filepath.Dir(f.CfgPath)); !isNotExist(err) {
		t.Fatal("執行完要刪掉暫存資料夾")
	}
	if !strings.Contains(o.AppendSystemPrompt, "旁白製作") || !strings.Contains(o.AppendSystemPrompt, "agent_context") || !strings.Contains(o.AppendSystemPrompt, "status=blocked") {
		t.Fatalf("系統提示不對:%s", o.AppendSystemPrompt)
	}
	if p := f.Prompts[0]; !strings.Contains(p, tk.ID) || !strings.Contains(p, "寫旁白") || !strings.Contains(p, "說明:寫旁白") || !strings.Contains(p, "ISS-1") {
		t.Fatalf("prompt 不對:%s", p)
	}
	got := h.task(tk.ID)
	if got.Status != "done" || got.Result != "已完成:整理好了" {
		t.Fatalf("要回報 done 與結果:%+v", got)
	}
	if len(h.roleRep) != 1 || len(h.plainRep) != 0 {
		t.Fatalf("要以角色身分回報:%v %v", h.roleRep, h.plainRep)
	}
	v := r.Status("o1")
	if len(v.History) != 1 || v.History[0].Outcome != "done" || v.History[0].CostUSD != 0.12 || v.Current != nil || !v.ClaudeFound {
		t.Fatalf("執行紀錄不對:%+v", v)
	}
	h.mu.Lock()
	storeDump := fmt.Sprint(h.store)
	h.mu.Unlock()
	// secret 不出現在參數、提示、log、狀態、任務、存下來的設定與日誌裡
	for name, s := range map[string]string{
		"參數": strings.Join(o.Args(f.Prompts[0]), " "), "log": logs(), "狀態": string(testutil.MustJSON(v)),
		"任務": string(testutil.MustJSON(got)), "存放": storeDump, "執行日誌": string(testutil.MustJSON(mustRunLog(t, r, tk.ID))),
	} {
		if strings.Contains(s, f.Secret) {
			t.Fatalf("%s 裡有 secret", name)
		}
	}
}

// 沒有工作資料夾:不給任何檔案工具,只有 omixor 工具,Dir 是暫存資料夾
func TestOptionsWithoutWorkdir(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true, AllowBash: true})
	h.add("narrator", "純對話")
	r.Tick(bg, "o1")
	o := f.Opts[0]
	if !o.NoTools || len(o.Tools) != 0 || !slices.Equal(o.AllowedTools, []string{"mcp__omixor"}) {
		t.Fatalf("沒有工作資料夾不能有檔案工具:%+v", o)
	}
	if o.Dir == "" || !f.DirOK || strings.HasPrefix(o.Dir, h.protected[0]) {
		t.Fatalf("Dir 要是暫存資料夾:%q", o.Dir)
	}
	if _, err := os.Stat(o.Dir); !isNotExist(err) {
		t.Fatal("暫存資料夾要刪掉")
	}
	if o.PermissionMode != "" {
		t.Fatalf("沒有工作資料夾維持原本的權限模式:%q", o.PermissionMode)
	}
	if a := o.Args("x"); slices.Contains(a, "Bash") {
		t.Fatal("沒有工作資料夾不能開 Bash")
	}
}

// Claude 失敗 → blocked(note 寫原因、不含 secret),不再重試
func TestFailureReportsBlocked(t *testing.T) {
	f := &runnertest.Claude{}
	f.Do = func(ctx context.Context, secret string) (*claude.Result, error) {
		return nil, errors.New("claude 結束但沒有結果:未登入 " + secret)
	}
	r, h, logs := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "會失敗")
	r.Tick(bg, "o1")
	got := h.task(tk.ID)
	if got.Status != "blocked" || len(got.Notes) == 0 || !strings.Contains(got.Notes[len(got.Notes)-1].Text, "自動執行失敗") {
		t.Fatalf("失敗要回報 blocked 並寫原因:%+v", got)
	}
	if strings.Contains(string(testutil.MustJSON(got)), f.Secret) || strings.Contains(logs(), f.Secret) {
		t.Fatal("回報與 log 不能有 secret")
	}
	v := r.Status("o1")
	if v.History[0].Outcome != "error" || v.LastError == "" || strings.Contains(string(testutil.MustJSON(v)), f.Secret) {
		t.Fatalf("執行狀態要記錯誤(不含 secret):%+v", v)
	}
	if r.Tick(bg, "o1") || len(f.Opts) != 1 {
		t.Fatal("失敗的任務不能一直重試")
	}

	// is_error 也算失敗
	f.Do = func(ctx context.Context, secret string) (*claude.Result, error) {
		return &claude.Result{Subtype: "error_max_turns", IsError: true, Text: "超過回合數"}, nil
	}
	tk2 := h.add("narrator", "is_error")
	r.Tick(bg, "o1")
	if s := h.task(tk2.ID).Status; s != "blocked" {
		t.Fatalf("is_error 要回報 blocked:%s", s)
	}
}

// Claude 自己回報 done:不重複回報(結果不被蓋掉),宿主收到 RoleFinished
func TestNoDoubleReport(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	f.Do = func(ctx context.Context, secret string) (*claude.Result, error) {
		st, res := "done", "Claude 自己寫的結果"
		if _, err := h.Report("o1", "T-1", service.TaskReport{Status: &st, Result: &res}); err != nil {
			return nil, err
		}
		return &claude.Result{Subtype: "success", Text: "最後的回覆", TotalCostUSD: 0.5}, nil
	}
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "自己回報")
	r.Tick(bg, "o1")
	got := h.task(tk.ID)
	if got.Status != "done" || got.Result != "Claude 自己寫的結果" {
		t.Fatalf("已回報 done 的不能再回報:%+v", got)
	}
	if len(h.roleRep) != 0 || !slices.Equal(h.finished, []string{"T-1:done"}) {
		t.Fatalf("不能再回報,要通知宿主:%v %v", h.roleRep, h.finished)
	}
	v := r.Status("o1")
	if v.History[0].Outcome != "done" || v.History[0].CostUSD != 0.5 || v.History[0].ReportedBy != ReportedByRole {
		t.Fatalf("紀錄不對:%+v", v.History[0])
	}
}

// 人工停止:任務回報 blocked「人工停止」
func TestStop(t *testing.T) {
	f := &runnertest.Claude{}
	started := make(chan struct{})
	f.Do = func(ctx context.Context, secret string) (*claude.Result, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	r, h, _ := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "跑很久")
	done := make(chan struct{})
	go func() { r.Tick(bg, "o1"); close(done) }()
	<-started
	v := r.Status("o1")
	if v.Current == nil || v.Current.TaskID != tk.ID || v.Current.LastOutput != "處理中…" {
		t.Fatalf("要看得到在跑的任務:%+v", v.Current)
	}
	if !r.StopTask() {
		t.Fatal("有在跑要能停")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("停止後要結束")
	}
	got := h.task(tk.ID)
	if got.Status != "blocked" || !strings.Contains(got.Notes[len(got.Notes)-1].Text, "人工停止") {
		t.Fatalf("要回報 blocked 人工停止:%+v", got)
	}
	if r.StopTask() {
		t.Fatal("沒有在跑時要回 false")
	}
}

// 找不到 claude:不領取,記在狀態
func TestNoClaude(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	r.Tune(func(d *Deps) { d.Find = func() string { return "" } })
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "沒有 claude")
	if r.Tick(bg, "o1") || len(f.Opts) != 0 {
		t.Fatal("找不到 claude 不能跑")
	}
	if s := h.task(tk.ID).Status; s != "queued" {
		t.Fatalf("任務要留在待領取:%s", s)
	}
	v := r.Status("o1")
	if v.ClaudeFound || !strings.Contains(v.LastError, "找不到 claude") {
		t.Fatalf("要記在狀態:%+v", v)
	}
}

// 系統設定關掉「自動執行」:不領新任務、不讀設定;畫面說明
func TestStopsWhenFeatureOff(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	h.add("narrator", "功能關閉")
	h.featOff = true
	if r.Tick(bg, "o1") || len(f.Opts) != 0 {
		t.Fatal("關掉自動執行時不應該領任務")
	}
	if v := r.Status("o1"); !v.Disabled || !strings.Contains(v.DisabledReason, "系統設定") {
		t.Fatalf("畫面要說明關閉了:%+v", v)
	}
	h.featOff = false
	if v := r.Status("o1"); v.Disabled {
		t.Fatal("打開後不應該標關閉")
	}
}

// 已被別人領走(409)就跳過
func TestSkipsLocked(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	tk := h.add("narrator", "被領走")
	if _, err := h.Claim("o1", service.ClaimInput{AgentID: "narrator", TaskID: tk.ID}, nil); err != nil {
		t.Fatal(err)
	}
	ran, err := r.runTask(bg, "o1", tk, Config{AutoRun: true}, "/fake/bin/claude", nil, nil)
	if ran || err != nil || len(f.Opts) != 0 {
		t.Fatalf("409 要跳過:%v %v", ran, err)
	}
}

// 領取失敗(不是 409):回錯誤,一段時間內迴圈不再試
func TestClaimErrorBacksOff(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	h.add("narrator", "領取會壞")
	now := time.Now()
	r.Tune(func(d *Deps) { d.Now = func() time.Time { return now } })
	r.host = failingClaimHost{h}
	if r.Tick(bg, "o1") {
		t.Fatal("領取失敗不算跑")
	}
	if v := r.Status("o1"); !strings.Contains(v.LastError, "領取 T-1 失敗") {
		t.Fatalf("要記錯誤:%q", v.LastError)
	}
	calls := h.claimCalls()
	r.Tick(bg, "o1")
	if h.claimCalls() != calls {
		t.Fatal("5 分鐘內不再試")
	}
	now = now.Add(6 * time.Minute)
	r.Tick(bg, "o1")
	if h.claimCalls() == calls {
		t.Fatal("5 分鐘後要再試")
	}
}

type failingClaimHost struct{ *fakeHost }

func (f failingClaimHost) Claim(org string, in service.ClaimInput, by any) (*service.ClaimResult, error) {
	f.fakeHost.mu.Lock()
	f.fakeHost.by = append(f.fakeHost.by, by)
	f.fakeHost.mu.Unlock()
	return nil, &service.Error{Code: 500, Msg: "核心暫時不能用"}
}

func (h *fakeHost) claimCalls() int { h.mu.Lock(); defer h.mu.Unlock(); return len(h.by) }

// 設定檢查與存檔
func TestConfigValidateAndSave(t *testing.T) {
	r, h, _ := setup(t, &runnertest.Claude{})
	bad := []Config{
		{Workdir: "relative/dir"},
		{Workdir: "/no/such/dir/omixor-test"},
		{Workdir: filepath.Dir(h.protected[0])}, // 包住資料資料夾
		{Effort: "turbo"},
		{Model: "--dangerously"},
		{TimeoutMinutes: 100000},
	}
	if err := os.MkdirAll(h.protected[0], 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range bad {
		_, err := Normalize(c, h.protected)
		var ue UserError
		if !errors.As(err, &ue) {
			t.Fatalf("要拒絕且是 UserError:%+v %v", c, err)
		}
		if _, err := r.SaveConfig("o1", "narrator", c); err == nil {
			t.Fatalf("存檔也要拒絕:%+v", c)
		}
	}
	c, err := Normalize(Config{AllowBash: true}, h.protected)
	if err != nil || c.AllowBash || c.TimeoutMinutes != 30 {
		t.Fatalf("沒有工作資料夾不開 Bash、逾時預設 30:%+v %v", c, err)
	}
	work := t.TempDir()
	saved, err := r.SaveConfig("o1", "narrator", Config{AutoRun: true, Model: " opus ", Effort: "max", Workdir: work, TimeoutMinutes: 45})
	if err != nil || saved.Model != "opus" {
		t.Fatalf("存檔:%+v %v", saved, err)
	}
	file, err := r.LoadConfig("o1")
	if err != nil {
		t.Fatal(err)
	}
	if got := file.Agents["narrator"]; !got.AutoRun || got.Model != "opus" || got.Effort != "max" || got.Workdir != work || got.TimeoutMinutes != 45 {
		t.Fatalf("存檔不對:%+v", got)
	}
	h.mu.Lock()
	raw := string(h.store["o1/agent-runner.json"])
	h.mu.Unlock()
	if !strings.Contains(raw, `"agents"`) || !strings.Contains(raw, `"narrator"`) {
		t.Fatalf("檔案格式不對:%s", raw)
	}
	if f, err := r.LoadConfig(""); err != nil || len(f.Agents) != 0 {
		t.Fatal("沒有組織是空的")
	}
}

// 人工啟動:autoRun 關著的角色也能跑(沒存設定用預設設定);回報 done;自動迴圈仍不會領它;by 原樣交給宿主
func TestManualStart(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	tk := h.add("triager", "人工啟動")
	if r.Tick(bg, "o1") {
		t.Fatal("沒有開自動執行的角色,迴圈不能領")
	}
	who := &struct{ name string }{"alice"}
	done, err := r.StartTask(bg, "o1", tk.ID, who)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	if s := h.task(tk.ID).Status; s != "done" {
		t.Fatalf("要回報 done:%s", s)
	}
	if len(h.by) != 1 || h.by[0] != any(who) {
		t.Fatalf("要把啟動的人交給宿主領取:%v", h.by)
	}
	if len(f.Opts) != 1 || !f.Opts[0].NoTools {
		t.Fatalf("沒存設定:預設設定、只用 omixor 工具:%+v", f.Opts)
	}
	// autoRun 開著的角色也能人工立刻啟動(不等迴圈)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tkA := h.add("narrator", "自動角色立刻跑")
	done, err = r.StartTask(bg, "o1", tkA.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	if s := h.task(tkA.ID).Status; s != "done" {
		t.Fatalf("自動角色的任務也要能人工啟動:%s", s)
	}
	// 存過設定:用角色的設定(模型)
	saveCfg(t, r, "triager", Config{AutoRun: false, Model: "haiku"})
	tk2 := h.add("triager", "有設定")
	done, err = r.StartTask(bg, "o1", tk2.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	if len(f.Opts) != 3 || f.Opts[2].Model != "haiku" {
		t.Fatalf("要用角色存的設定:%+v", f.Opts)
	}
}

// 人工啟動的檢查:任務不存在、不是待領取、角色停用、找不到 claude、功能關閉都回 UserError,而且不領取
func TestManualStartGates(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	untouched := func(id string) {
		t.Helper()
		if s := h.task(id).Status; s != "queued" {
			t.Fatalf("不該領取:%s", s)
		}
	}
	userErr := func(err error, want string) {
		t.Helper()
		var ue UserError
		if !errors.As(err, &ue) || !strings.Contains(ue.Message, want) {
			t.Fatalf("要是含「%s」的 UserError:%v", want, err)
		}
	}
	_, err := r.StartTask(bg, "o1", "T-nope", nil)
	userErr(err, "找不到任務")
	_, err = r.StartTask(bg, "", "T-1", nil)
	userErr(err, "還沒有組織")
	claimed := h.add("triager", "已領取")
	if _, err := h.Claim("o1", service.ClaimInput{AgentID: "triager", TaskID: claimed.ID}, nil); err != nil {
		t.Fatal(err)
	}
	_, err = r.StartTask(bg, "o1", claimed.ID, nil)
	userErr(err, "待領取")
	tk := h.add("narrator", "沒有 claude")
	r.Tune(func(d *Deps) { d.Find = func() string { return "" } })
	_, err = r.StartTask(bg, "o1", tk.ID, nil)
	userErr(err, "claude")
	untouched(tk.ID)
	r.Tune(func(d *Deps) { d.Find = func() string { return "/fake/bin/claude" } })
	h.setAgentActive("narrator", false)
	_, err = r.StartTask(bg, "o1", tk.ID, nil)
	userErr(err, "停用")
	untouched(tk.ID)
	other := h.add("triager", "功能關閉")
	h.featOff = true
	_, err = r.StartTask(bg, "o1", other.ID, nil)
	userErr(err, "系統設定")
	untouched(other.ID)
	if len(f.Opts) != 0 {
		t.Fatalf("被擋下不能執行 claude:%d", len(f.Opts))
	}
}

// 一次一筆:已有任務在跑時人工啟動回錯誤(不排隊);結束後可再啟動
func TestManualStartBusy(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	f := &runnertest.Claude{Do: func(ctx context.Context, _ string) (*claude.Result, error) {
		started <- struct{}{}
		<-release
		return &claude.Result{Subtype: "success", Text: "ok"}, nil
	}}
	r, h, _ := setup(t, f)
	t1 := h.add("triager", "第一筆")
	t2 := h.add("triager", "第二筆")
	done, err := r.StartTask(bg, "o1", t1.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := r.StartTask(bg, "o1", t2.ID, nil); err == nil || !strings.Contains(err.Error(), "已有任務") {
		t.Fatalf("忙碌中要錯誤:%v", err)
	}
	close(release)
	<-done
	if s := h.task(t2.ID).Status; s != "queued" {
		t.Fatalf("第二筆不能被領:%s", s)
	}
	done, err = r.StartTask(bg, "o1", t2.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
}

// 不同角色同時存設定:整份讀出改寫回,沒有鎖會互相蓋掉
func TestSaveConfigConcurrentKeepsAll(t *testing.T) {
	r, _, _ := setup(t, &runnertest.Claude{})
	var wg sync.WaitGroup
	n := 20
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := r.SaveConfig("o-conc", fmt.Sprintf("g%d", i), Config{AutoRun: true}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	f, err := r.LoadConfig("o-conc")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Agents) != n {
		t.Fatalf("同時存 %d 個角色,只剩 %d 個", n, len(f.Agents))
	}
}

func TestParseClaudeAuth(t *testing.T) {
	cases := []struct {
		name string
		out  string
		err  error
		want loginState
	}{
		{"已登入", `{"loggedIn":true,"authMethod":"x"}`, nil, loginIn},
		{"未登入", `{"loggedIn":false,"authMethod":"none"}`, nil, loginOut},
		{"未登入但結束碼非 0", `{"loggedIn":false}`, errors.New("exit status 1"), loginOut},
		{"純文字未登入", "Not logged in. Run claude auth login", nil, loginOut},
		{"逾時沒有輸出", "", context.DeadlineExceeded, loginUnknown},
		{"看不懂", "error: unknown command 'auth'", errors.New("exit status 1"), loginUnknown},
		{"JSON 沒有 loggedIn", `{"x":1}`, nil, loginUnknown},
	}
	for _, c := range cases {
		if got := parseClaudeAuth([]byte(c.out), c.err); got != c.want {
			t.Errorf("%s:got %d want %d", c.name, got, c.want)
		}
	}
}

// 未登入:迴圈不領任務、人工啟動被擋;lastError 只記一次;登入後恢復
func TestNotLoggedIn(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	calls := 0
	state := `{"loggedIn":false}`
	r.Tune(func(d *Deps) {
		d.AuthStatus = func(context.Context, string) ([]byte, error) { calls++; return []byte(state), nil }
	})
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "未登入")
	if r.Tick(bg, "o1") || len(f.Opts) != 0 {
		t.Fatal("未登入不能跑")
	}
	if s := h.task(tk.ID).Status; s != "queued" {
		t.Fatalf("任務要留在待領取:%s", s)
	}
	r.Tick(bg, "o1")
	if calls != 1 {
		t.Fatalf("30 秒內要用快取,檢查了 %d 次", calls)
	}
	if _, err := r.StartTask(bg, "o1", tk.ID, nil); err == nil || !strings.Contains(err.Error(), "登入") {
		t.Fatalf("未登入要擋人工啟動:%v", err)
	}
	if s := h.task(tk.ID).Status; s != "queued" {
		t.Fatalf("人工啟動被擋後任務要留在待領取:%s", s)
	}
	v := r.Status("o1")
	if !v.ClaudeFound || v.ClaudeLoggedIn || v.ClaudeLoginChecking || v.ClaudeLoginHint == "" || v.LastError != loginOutError {
		t.Fatalf("view 不對:%+v", v)
	}
	expire := func() { r.st.mu.Lock(); r.st.loginAt = time.Time{}; r.st.mu.Unlock() }
	// 逾時/看不懂:不是已登入
	expire()
	r.Tune(func(d *Deps) {
		d.AuthStatus = func(context.Context, string) ([]byte, error) { return nil, context.DeadlineExceeded }
	})
	if r.Tick(bg, "o1") || len(f.Opts) != 0 {
		t.Fatal("無法確認時不能跑")
	}
	// 登入後(快取過期)會跑
	expire()
	state = `{"loggedIn":true}`
	r.Tune(func(d *Deps) {
		d.AuthStatus = func(context.Context, string) ([]byte, error) { return []byte(state), nil }
	})
	if !r.Tick(bg, "o1") || len(f.Opts) != 1 {
		t.Fatal("登入後要能跑")
	}
}

// MCP 不能用:init 是 pending 而且沒呼叫任何 omixor 工具 → 不報 done,報 blocked,錯誤帶 MCP 狀態,執行日誌留下
func TestMCPPendingNoToolCallBlocked(t *testing.T) {
	f := &runnertest.Claude{Preamble: func() []claude.Event { return runnertest.MCPEvents("pending", false) }}
	r, h, _ := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "沒連上")
	r.Tick(bg, "o1")
	got := h.task(tk.ID)
	if got.Status != "blocked" || len(got.Notes) == 0 || !strings.Contains(got.Notes[len(got.Notes)-1].Text, "MCP 狀態:pending") {
		t.Fatalf("要 blocked 並寫 MCP 狀態:%+v", got)
	}
	hist := r.Status("o1").History[0]
	if hist.Outcome != "error" || !strings.Contains(hist.Error, "pending") {
		t.Fatalf("執行紀錄要是 error 並帶原因:%+v", hist)
	}
	l, _ := r.Log("o1", tk.ID, "")
	if l == nil || l.MCPStatus != "omixor:pending" || l.Outcome != "error" {
		t.Fatalf("日誌不對:%+v", l)
	}
}

// init 就是 failed:馬上中止(取消 context),任務 blocked
func TestMCPFailedAbortsEarly(t *testing.T) {
	f := &runnertest.Claude{Preamble: func() []claude.Event { return runnertest.MCPEvents("failed", false) }}
	f.Do = func(ctx context.Context, secret string) (*claude.Result, error) {
		if ctx.Err() == nil {
			return &claude.Result{Subtype: "success", Text: "不該走到這裡"}, nil
		}
		return nil, ctx.Err()
	}
	r, h, _ := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "連線失敗")
	r.Tick(bg, "o1")
	got := h.task(tk.ID)
	if got.Status != "blocked" || !strings.Contains(got.Notes[len(got.Notes)-1].Text, "MCP 狀態:failed") {
		t.Fatalf("要 blocked 並寫 MCP 狀態:%+v", got)
	}
	if hist := r.Status("o1").History[0]; hist.Outcome != "error" || !strings.Contains(hist.Error, "failed") {
		t.Fatalf("執行紀錄不對:%+v", hist)
	}
}

// 連上了、有呼叫工具、但角色沒回報:補回報 done(標記 runner)
func TestMCPConnectedFallbackDone(t *testing.T) {
	r, h, _ := setup(t, &runnertest.Claude{})
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "沒回報")
	r.Tick(bg, "o1")
	if got := h.task(tk.ID); got.Status != "done" {
		t.Fatalf("要補回報 done:%+v", got)
	}
	if hist := r.Status("o1").History[0]; hist.ReportedBy != ReportedByRunner || hist.Outcome != "done" {
		t.Fatalf("要標 runner:%+v", hist)
	}
}

// 呼叫了 omixor 工具但全部失敗(沒回報):不能補報 done,報 blocked、執行紀錄 error,說明帶呼叫次數與最後一筆錯誤
func TestMCPAllCallsFailedBlocked(t *testing.T) {
	f := &runnertest.Claude{Preamble: func() []claude.Event {
		return []claude.Event{
			&claude.Init{SessionID: "s1", Model: "m", MCPServers: []claude.MCPServer{{Name: "omixor", Status: "connected"}}},
			runnertest.ToolUse("a", "mcp__omixor__agent_context", `{}`), runnertest.ToolResult("a", "unavailable", true),
			runnertest.ToolUse("b", "mcp__omixor__issues", `{}`), runnertest.ToolResult("b", "permission denied", true),
		}
	}}
	r, h, _ := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "全部失敗")
	r.Tick(bg, "o1")
	got := h.task(tk.ID)
	note := ""
	if len(got.Notes) > 0 {
		note = got.Notes[len(got.Notes)-1].Text
	}
	if got.Status != "blocked" || !strings.Contains(note, "全部失敗") || !strings.Contains(note, "呼叫 2 次") || !strings.Contains(note, "permission denied") {
		t.Fatalf("要 blocked 並說明全部失敗:%+v", got)
	}
	if hist := r.Status("o1").History[0]; hist.Outcome != "error" || hist.ReportedBy != ReportedByRunner {
		t.Fatalf("執行紀錄要是 error:%+v", hist)
	}
}

// 失敗之外還有一次成功:維持補回報 done
func TestMCPSomeCallsFailedStillDone(t *testing.T) {
	f := &runnertest.Claude{Preamble: func() []claude.Event {
		return []claude.Event{
			&claude.Init{SessionID: "s1", Model: "m", MCPServers: []claude.MCPServer{{Name: "omixor", Status: "connected"}}},
			runnertest.ToolUse("a", "mcp__omixor__agent_context", `{}`), runnertest.ToolResult("a", "boom", true),
			runnertest.ToolUse("b", "mcp__omixor__issues", `{}`), runnertest.ToolResult("b", "ok", false),
		}
	}}
	r, h, _ := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "部分失敗")
	r.Tick(bg, "o1")
	if got := h.task(tk.ID); got.Status != "done" {
		t.Fatalf("有成功的呼叫要補回報 done:%+v", got)
	}
}

func TestMCPGate(t *testing.T) {
	for st, want := range map[string]mcpDecision{"connected": mcpProceed, "pending": mcpWatch, "failed": mcpAbort, "needs-auth": mcpAbort, "": mcpAbort} {
		if got := mcpGate(st); got != want {
			t.Fatalf("%q:%v 應為 %v", st, got, want)
		}
	}
}

// 以角色身分回報被拒(角色執行中被停用、舊 server):退回一般回報,結果不能掉並記 log
func TestReportFallsBackWhenWorkerRejected(t *testing.T) {
	r, h, logs := setup(t, &runnertest.Claude{})
	h.badWorker = true
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "退回一般回報")
	r.Tick(bg, "o1")
	got := h.task(tk.ID)
	if got.Status != "done" || got.Result != "已完成:整理好了" || len(h.roleRep) != 0 || len(h.plainRep) != 1 {
		t.Fatalf("要退回一般回報:%+v %v", got, h.plainRep)
	}
	if !strings.Contains(logs(), "改用一般回報") {
		t.Fatalf("要記 log:%s", logs())
	}
}

// 沒有驗證碼(舊 server)或驗證碼不對:都退回一般回報
func TestReportForRoleFallback(t *testing.T) {
	r, h, _ := setup(t, &runnertest.Claude{})
	for _, code := range []string{"", "000000x"} {
		tk := h.add("narrator", "退回 "+code)
		if _, err := h.Claim("o1", service.ClaimInput{AgentID: "narrator", TaskID: tk.ID}, nil); err != nil {
			t.Fatal(err)
		}
		done, result := "done", "結果"
		if err := r.reportForRole("o1", tk.ID, code, service.TaskReport{Status: &done, Result: &result}); err != nil {
			t.Fatal(code, err)
		}
		if got := h.task(tk.ID); got.Status != "done" || got.Result != result {
			t.Fatalf("%q:%+v", code, got)
		}
	}
}

// 執行中會續約(用系統身分回報 inProgress)
func TestRenewsWhileRunning(t *testing.T) {
	f := &runnertest.Claude{Do: func(ctx context.Context, _ string) (*claude.Result, error) {
		time.Sleep(120 * time.Millisecond)
		return &claude.Result{Subtype: "success", Text: "ok"}, nil
	}}
	r, h, _ := setup(t, f)
	r.Tune(func(d *Deps) { d.RenewEvery = 20 * time.Millisecond })
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "跑比較久")
	r.Tick(bg, "o1")
	h.mu.Lock()
	n := h.renews
	h.mu.Unlock()
	if n < 2 || h.task(tk.ID).Status != "done" {
		t.Fatalf("要續約:%d", n)
	}
}

// 迴圈:Run 領取排隊中的任務、Wake 提早檢查、ctx 取消就結束
func TestRunLoop(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	r.Tune(func(d *Deps) { d.Interval = time.Hour }) // 只靠 Wake
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	ctx, cancel := context.WithCancel(bg)
	stopped := make(chan struct{})
	go func() { r.Run(ctx); close(stopped) }()
	testutil.WaitFor(t, func() bool { return r.Status("o1").Loop }, "o1 迴圈啟動")
	tk := h.add("narrator", "迴圈領取")
	r.Wake()
	testutil.WaitFor(t, func() bool { return h.task(tk.ID).Status == "done" }, "任務完成")
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("ctx 取消後要結束")
	}
	if r.Status("o1").Loop {
		t.Fatal("結束後 loop 要是 false")
	}
}

// 迴圈收到宿主的變動通知(Subscribe)會提早檢查
func TestRunLoopWakesOnHostEvent(t *testing.T) {
	f := &runnertest.Claude{}
	h := newFakeHost(t)
	ev := make(chan struct{}, 1)
	r := New(subHost{h, ev}, Deps{
		Run: f.Run, Find: func() string { return "/fake/bin/claude" }, Interval: time.Hour,
		AuthStatus: func(context.Context, string) ([]byte, error) { return []byte(`{"loggedIn":true}`), nil },
		Logf:       func(string, ...any) {},
	})
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	go r.Run(ctx)
	testutil.WaitFor(t, func() bool { return r.Status("o1").Loop }, "o1 迴圈啟動")
	tk := h.add("narrator", "通知喚醒")
	ev <- struct{}{}
	testutil.WaitFor(t, func() bool { return h.task(tk.ID).Status == "done" }, "任務完成")
}

type subHost struct {
	*fakeHost
	ch chan struct{}
}

func (s subHost) Subscribe() (<-chan struct{}, func()) { return s.ch, func() {} }

// 重開程式後,執行紀錄從日誌檔補回(最新的在前、不重複)
func TestViewSeedsHistoryFromLogs(t *testing.T) {
	r, h, _ := setup(t, &runnertest.Claude{})
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "第一筆")
	r.Tick(bg, "o1")
	r2 := New(h, Deps{Find: func() string { return "/fake/bin/claude" }, Logf: func(string, ...any) {},
		AuthStatus: func(context.Context, string) ([]byte, error) { return []byte(`{"loggedIn":true}`), nil }})
	v := r2.Status("o1")
	if len(v.History) != 1 || v.History[0].TaskID != tk.ID || v.History[0].Org != "o1" || v.History[0].EntryCount == 0 {
		t.Fatalf("要從日誌補回:%+v", v.History)
	}
	if v2 := r2.Status("o1"); len(v2.History) != 1 {
		t.Fatalf("不能重複補:%d", len(v2.History))
	}
}

// 畫面資料的 JSON 欄位不能變(web 的 AutoRunner、RunLog 依賴)
func TestViewJSONShape(t *testing.T) {
	r, h, _ := setup(t, &runnertest.Claude{})
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	h.add("narrator", "x")
	r.Tick(bg, "o1")
	var m map[string]any
	if err := json.Unmarshal(testutil.MustJSON(r.Status("o1")), &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"agents", "claudeBin", "claudeFound", "claudeLoggedIn", "claudeLoginChecking", "current", "efforts", "history", "loop", "org", "disabled"} {
		if _, ok := m[k]; !ok {
			t.Errorf("少了欄位 %s", k)
		}
	}
	rec := m["history"].([]any)[0].(map[string]any)
	for _, k := range []string{"agentId", "agentName", "costUsd", "durationSeconds", "finishedAt", "outcome", "startedAt", "taskId", "title", "entryCount", "reportedBy", "runId", "serverCalls", "toolCalls"} {
		if _, ok := rec[k]; !ok {
			t.Errorf("紀錄少了欄位 %s", k)
		}
	}
	if _, ok := rec["org"]; ok {
		t.Error("org 不能輸出")
	}
	row := m["agents"].([]any)[0].(map[string]any)
	for _, k := range []string{"active", "config", "id", "name"} {
		if _, ok := row[k]; !ok {
			t.Errorf("角色列少了欄位 %s", k)
		}
	}
}

// Start 在背景跑迴圈、重複 Start 沒有作用、Shutdown 等它結束後可再 Start;沒有 Start 就不會自己跑
func TestStartShutdown(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	r.Tune(func(d *Deps) { d.Interval = time.Hour })
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "預設不自動啟動")
	time.Sleep(50 * time.Millisecond)
	r.Wake()
	if h.task(tk.ID).Status != "queued" || r.Status("o1").Loop {
		t.Fatal("沒有 Start 不能自己跑")
	}
	r.Shutdown() // 沒啟動過:空操作
	r.Start(bg)
	r.Start(bg)
	testutil.WaitFor(t, func() bool { return r.Status("o1").Loop }, "o1 迴圈啟動")
	r.Wake()
	testutil.WaitFor(t, func() bool { return h.task(tk.ID).Status == "done" }, "任務完成")
	r.Shutdown()
	if r.Status("o1").Loop {
		t.Fatal("Shutdown 後 loop 要是 false")
	}
	r.Start(bg)
	testutil.WaitFor(t, func() bool { return r.Status("o1").Loop }, "o1 迴圈啟動")
	r.Shutdown()
}

// History 不碰網路:有紀錄就回(含重開後從日誌補回);LoginStatus 回 claude 狀態與說明
func TestHistoryAndLoginStatus(t *testing.T) {
	r, h, _ := setup(t, &runnertest.Claude{})
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	h.add("narrator", "x")
	r.Tick(bg, "o1")
	if got := r.History("o1"); len(got) != 1 || got[0].Outcome != "done" {
		t.Fatalf("%v", got)
	}
	if got := r.History("o2"); len(got) != 0 {
		t.Fatalf("別的組織不能看到:%v", got)
	}
	if bin, ok, hint := r.LoginStatus(bg); bin == "" || !ok || hint != "" {
		t.Fatalf("%q %v %q", bin, ok, hint)
	}
	r.Tune(func(d *Deps) { d.Find = func() string { return "" } })
	if bin, ok, hint := r.LoginStatus(bg); bin != "" || ok || hint == "" {
		t.Fatalf("找不到 claude:%q %v %q", bin, ok, hint)
	}
}

// 工作資料夾是符號連結:角色拿到的是解開後的路徑(權限規則比的是那個)
func TestSymlinkWorkdirResolved(t *testing.T) {
	f := &runnertest.Claude{}
	r, h, _ := setup(t, f)
	real := realPath(t.TempDir())
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	saveCfg(t, r, "narrator", Config{AutoRun: true, Workdir: link})
	approveRole(t, r, "narrator")
	h.add("narrator", "連結資料夾")
	if !r.Tick(bg, "o1") {
		t.Fatal("要跑")
	}
	if o := f.Opts[0]; o.Dir != real || !strings.Contains(o.AppendSystemPrompt, "工作資料夾是 "+real+",") {
		t.Fatalf("要用解開後的路徑:%q\n%s", o.Dir, o.AppendSystemPrompt)
	}
}

// 回報的 result 和執行日誌一樣遮蔽機密,保留換行與 git commit id
func TestReportMasksSecrets(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	t.Setenv("OMIXOR_TEST_API_KEY", "env-value-123456")
	f := &runnertest.Claude{}
	f.Do = func(_ context.Context, secret string) (*claude.Result, error) {
		return &claude.Result{Text: "修好了\ncommit " + sha + "\nDB_PASSWORD=hunter2hunter2\n" + secret + " env-value-123456"}, nil
	}
	r, h, _ := setup(t, f)
	saveCfg(t, r, "narrator", Config{AutoRun: true})
	tk := h.add("narrator", "遮蔽")
	r.Tick(bg, "o1")
	got := h.task(tk.ID)
	out := string(testutil.MustJSON(got)) + string(testutil.MustJSON(r.Status("o1")))
	for _, bad := range []string{f.Secret, "hunter2hunter2", "env-value-123456"} {
		if strings.Contains(out, bad) {
			t.Fatalf("回報或狀態裡有機密 %q:%s", bad, out)
		}
	}
	if got.Status != "done" || !strings.Contains(got.Result, "修好了\ncommit "+sha+"\n") {
		t.Fatalf("要保留換行與 commit id:%+v", got)
	}
}

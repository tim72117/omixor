package service_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/store"
)

const testRunner = "runner-alice-1"

// runnerEnv alice 的 runner 回報過一次,帶一筆連到受限專案外的任務紀錄
func runnerEnv(t *testing.T, st store.Store) (svc *service.Service, boss, alice, bob *model.Principal, task string) {
	t.Helper()
	svc, _, boss, alice, bob = issueEnv(t, st)
	tk, err := svc.AssignTask(boss, "o1", service.TaskInput{AgentID: "dev", Title: "跑一次"})
	if err != nil {
		t.Fatal(err)
	}
	syncRunner(t, svc, alice, service.RunnerSyncInput{Name: "alice 的電腦", Runs: []model.RunnerRun{{
		RunID: tk.ID + "-1", TaskID: tk.ID, AgentID: "fake", Title: "假標題", Outcome: "done", Error: "password=hunter2",
		Entries: []model.RunnerLogEntry{{Kind: "tool_result", Text: "token=abcdef123456"}},
	}}})
	return svc, boss, alice, bob, tk.ID
}

func syncRunner(t *testing.T, svc *service.Service, p *model.Principal, in service.RunnerSyncInput) *service.RunnerSyncResult {
	t.Helper()
	res, err := svc.SyncRunner(p, "o1", testRunner, in)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func inBrowser(p *model.Principal) *model.Principal {
	q := *p
	q.Browser = true
	return &q
}

func TestRunnerRunsScrubbedAndDetailLimited(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, boss, alice, bob, task := runnerEnv(t, st)
		for name, p := range map[string]*model.Principal{"擁有者": alice, "組織管理員": boss} {
			run, err := svc.GetRunnerRun(p, "o1", testRunner, task+"-1")
			if err != nil {
				t.Fatal(name, err)
			}
			if run.AgentID != "dev" || run.Title != "跑一次" {
				t.Fatalf("%s:角色與標題以 server 為準:%+v", name, run)
			}
			if len(run.Entries) != 1 || strings.Contains(run.Entries[0].Text, "abcdef123456") || strings.Contains(run.Error, "hunter2") {
				t.Fatalf("%s:要有日誌且機密遮蔽:%+v", name, run)
			}
		}
		run, err := svc.GetRunnerRun(bob, "o1", testRunner, task+"-1")
		if err != nil {
			t.Fatal(err)
		}
		if !run.DetailHidden || len(run.Entries) != 0 || run.Error != "" {
			t.Fatalf("其他成員只看摘要:%+v", run)
		}
	})
}

// 任務連到受限專案的 Issue:不是專案成員的人列不到紀錄、單筆 404,runner 上也不顯示在跑它
func TestRunnerRunsFollowProjectVisibility(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, boss, alice, bob, _ := runnerEnv(t, st)
		pr, err := svc.CreateProject(boss, "o1", service.ProjectInput{Name: "機密", Key: "SEC", Restricted: true})
		if err != nil {
			t.Fatal(err)
		}
		iss, err := svc.CreateIssue(boss, "o1", service.IssueInput{Title: "受限", Project: &pr.ID})
		if err != nil {
			t.Fatal(err)
		}
		tk, err := svc.AssignTask(boss, "o1", service.TaskInput{AgentID: "dev", Title: "受限任務", Issue: iss.ID})
		if err != nil {
			t.Fatal(err)
		}
		// 看不到任務的人回報它:紀錄與目前任務都不收
		syncRunner(t, svc, alice, service.RunnerSyncInput{TaskID: tk.ID, Runs: []model.RunnerRun{{RunID: "hidden-1", TaskID: tk.ID, Outcome: "done"}}})
		if _, err := st.GetRunnerRun("o1", testRunner, "hidden-1"); err == nil {
			t.Fatal("看不到的任務的紀錄不能收")
		}
		if _, err := svc.SyncRunner(boss, "o1", "runner-boss-01", service.RunnerSyncInput{TaskID: tk.ID, Runs: []model.RunnerRun{{RunID: "b-1", TaskID: tk.ID, Outcome: "done"}}}); err != nil {
			t.Fatal(err)
		}
		l, err := svc.ListRunnerRuns(bob, "o1", tk.ID)
		if err != nil || len(l) != 0 {
			t.Fatalf("非專案成員列不到:%v %+v", err, l)
		}
		_, err = svc.GetRunnerRun(bob, "o1", "runner-boss-01", "b-1")
		wantCode(t, "非專案成員讀單筆", err, 404)
		runners, err := svc.ListRunners(bob, "o1")
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range runners {
			if r.TaskID == tk.ID {
				t.Fatalf("runner 清單不能露出看不到的任務:%+v", r)
			}
		}
	})
}

func TestRunnerIDOwnedByFirstReporter(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, _, _, bob, _ := runnerEnv(t, st)
		_, err := svc.SyncRunner(bob, "o1", testRunner, service.RunnerSyncInput{})
		wantCode(t, "別人不能接手 runner id", err, 403)
		_, err = svc.SyncRunner(inBrowser(bob), "o1", "runner-bob-001", service.RunnerSyncInput{})
		wantCode(t, "網頁登入不能回報", err, 403)
	})
}

// 會讓那台開始執行的指令只有擁有者能下;組織管理員只能暫停、停止
func TestRunnerStartOnlyOwner(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, boss, alice, _, task := runnerEnv(t, st)
		syncRunner(t, svc, alice, service.RunnerSyncInput{RemoteControl: true})
		for _, action := range []string{model.RunnerStart, model.RunnerResume} {
			wantCode(t, "組織管理員不能 "+action, svc.CommandRunner(inBrowser(boss), "o1", testRunner, model.RunnerCommand{Action: action, TaskID: task}), 403)
		}
		if res := syncRunner(t, svc, alice, service.RunnerSyncInput{RemoteControl: true}); res.Command != nil {
			t.Fatalf("被拒的指令不能留下:%+v", res.Command)
		}
		if err := svc.CommandRunner(inBrowser(boss), "o1", testRunner, model.RunnerCommand{Action: model.RunnerPause}); err != nil {
			t.Fatal("組織管理員可以暫停:", err)
		}
		syncRunner(t, svc, alice, service.RunnerSyncInput{RemoteControl: true, TaskID: task})
		if err := svc.CommandRunner(inBrowser(boss), "o1", testRunner, model.RunnerCommand{Action: model.RunnerStop}); err != nil {
			t.Fatal("組織管理員可以停止:", err)
		}
		for name, want := range map[*model.Principal]bool{alice: true, boss: false} {
			l, err := svc.ListRunners(name, "o1")
			if err != nil || len(l) != 1 || !l[0].CanControl || l[0].IsOwner != want {
				t.Fatalf("擁有者標記(%v):%+v %v", want, l, err)
			}
		}
	})
}

// 那台關閉日誌上傳:清單看得到,紀錄不存任何日誌文字(就算送來的內容帶著)
func TestRunnerLogsOff(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, _, alice, _, task := runnerEnv(t, st)
		syncRunner(t, svc, alice, service.RunnerSyncInput{LogsOff: true, Runs: []model.RunnerRun{{
			RunID: "off-1", TaskID: task, Outcome: "error", Error: "SECRETLINE", MCPStatus: "SECRETLINE", ToolCalls: 2,
			Entries: []model.RunnerLogEntry{{Kind: "text", Text: "SECRETLINE", Tool: "SECRETLINE", Args: "SECRETLINE"}},
		}}})
		run, err := svc.GetRunnerRun(alice, "o1", testRunner, "off-1")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(run)
		if !run.LogsOff || run.ToolCalls != 2 || run.Outcome != "error" || strings.Contains(string(b), "SECRETLINE") {
			t.Fatalf("只留摘要:%s", b)
		}
		l, err := svc.ListRunners(alice, "o1")
		if err != nil || !l[0].LogsOff {
			t.Fatalf("清單要標示:%+v %v", l, err)
		}
		syncRunner(t, svc, alice, service.RunnerSyncInput{})
		if l, _ = svc.ListRunners(alice, "o1"); l[0].LogsOff {
			t.Fatal("本機打開後要跟著更新")
		}
	})
}

func TestRunnerCommandRules(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, _, alice, bob, task := runnerEnv(t, st)
		preview, err := svc.PreviewTask(alice, "o1", task)
		if err != nil {
			t.Fatal(err)
		}
		start := model.RunnerCommand{Action: model.RunnerStart, TaskID: task, Digest: preview.Digest}
		pause := model.RunnerCommand{Action: model.RunnerPause}

		wantCode(t, "token(非網頁)不能下指令", svc.CommandRunner(alice, "o1", testRunner, pause), 403)
		wantCode(t, "別的成員不能下指令", svc.CommandRunner(inBrowser(bob), "o1", testRunner, pause), 403)
		for _, action := range []string{model.RunnerStart, model.RunnerResume} {
			wantCode(t, "本機沒允許不能 "+action, svc.CommandRunner(inBrowser(alice), "o1", testRunner, model.RunnerCommand{Action: action, TaskID: task}), 409)
		}
		wantCode(t, "沒有在執行不能 stop", svc.CommandRunner(inBrowser(alice), "o1", testRunner, model.RunnerCommand{Action: model.RunnerStop}), 409)

		syncRunner(t, svc, alice, service.RunnerSyncInput{RemoteControl: true})
		if err := svc.CommandRunner(inBrowser(alice), "o1", testRunner, start); err != nil {
			t.Fatal(err)
		}
		wantCode(t, "上一個指令還沒取走", svc.CommandRunner(inBrowser(alice), "o1", testRunner, start), 409)
		if res := syncRunner(t, svc, alice, service.RunnerSyncInput{RemoteControl: true}); res.Command == nil || *res.Command != start {
			t.Fatalf("要拿到 start:%+v", res.Command)
		}
		if res := syncRunner(t, svc, alice, service.RunnerSyncInput{RemoteControl: true}); res.Command != nil {
			t.Fatalf("指令只給一次:%+v", res.Command)
		}
		// 下指令後本機關掉:不交付
		if err := svc.CommandRunner(inBrowser(alice), "o1", testRunner, start); err != nil {
			t.Fatal(err)
		}
		if res := syncRunner(t, svc, alice, service.RunnerSyncInput{}); res.Command != nil {
			t.Fatalf("本機關掉後不交付 start:%+v", res.Command)
		}
		// pause 可以蓋掉待取的 start
		syncRunner(t, svc, alice, service.RunnerSyncInput{RemoteControl: true})
		if err := svc.CommandRunner(inBrowser(alice), "o1", testRunner, start); err != nil {
			t.Fatal(err)
		}
		if err := svc.CommandRunner(inBrowser(alice), "o1", testRunner, pause); err != nil {
			t.Fatal(err)
		}
		if res := syncRunner(t, svc, alice, service.RunnerSyncInput{RemoteControl: true}); res.Command == nil || res.Command.Action != model.RunnerPause {
			t.Fatalf("要拿到 pause:%+v", res.Command)
		}
		// 過期的指令不交付;離線的 runner 不收指令
		now := model.Now().Time
		svc.Now = func() time.Time { return now }
		syncRunner(t, svc, alice, service.RunnerSyncInput{RemoteControl: true})
		if err := svc.CommandRunner(inBrowser(alice), "o1", testRunner, start); err != nil {
			t.Fatal(err)
		}
		svc.Now = func() time.Time { return now.Add(2 * time.Minute) }
		wantCode(t, "離線", svc.CommandRunner(inBrowser(alice), "o1", testRunner, pause), 409)
		if res := syncRunner(t, svc, alice, service.RunnerSyncInput{RemoteControl: true}); res.Command != nil {
			t.Fatalf("過期的指令不能執行:%+v", res.Command)
		}
	})
}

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

func editable(auto bool, m string) model.RunnerEditable {
	return model.RunnerEditable{AutoRun: auto, Model: m, TimeoutMinutes: 30}
}

// reported alice 的 runner 回報:dev 角色有工作資料夾(自動執行關著)
func reported(remote bool, results ...model.RunnerSettingResult) service.RunnerSyncInput {
	return service.RunnerSyncInput{RemoteControl: remote, SettingResults: results, Settings: &[]model.RunnerAgentSetting{{
		AgentID: "dev", RunnerEditable: editable(false, "opus"), Workdir: "~/work/token=abcdef123456/app", AllowBash: true, Revision: "ab12",
	}}}
}

func TestRunnerSettingsVisibility(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, boss, alice, bob, _ := runnerEnv(t, st)
		v, err := svc.GetRunnerSettings(inBrowser(alice), "o1", testRunner)
		if err != nil || v.Supported || len(v.Agents) != 0 {
			t.Fatalf("舊版 runner 沒回報設定:%+v %v", v, err)
		}
		wantCode(t, "舊版不能改", svc.ChangeRunnerSetting(inBrowser(alice), "o1", testRunner,
			model.RunnerSettingInput{AgentID: "dev", RunnerEditable: editable(true, "")}), 409)

		syncRunner(t, svc, alice, reported(false))
		for name, p := range map[string]*model.Principal{"擁有者": alice, "組織管理員": boss} {
			v, err := svc.GetRunnerSettings(inBrowser(p), "o1", testRunner)
			if err != nil || !v.Supported || len(v.Agents) != 1 || v.IsOwner != (p == alice) {
				t.Fatalf("%s:%+v %v", name, v, err)
			}
			if w := v.Agents[0].Workdir; strings.Contains(w, "abcdef123456") || !strings.HasPrefix(w, "~/work/") || !strings.HasSuffix(w, "/app") {
				t.Fatalf("路徑只遮像機密的片段:%q", w)
			}
		}
		_, err = svc.GetRunnerSettings(inBrowser(bob), "o1", testRunner)
		wantCode(t, "其他成員看不到", err, 403)
		_, err = svc.GetRunnerSettings(alice, "o1", testRunner)
		wantCode(t, "非網頁登入看不到", err, 403)
		list, err := svc.ListRunners(bob, "o1")
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(list); strings.Contains(string(b), "work") {
			t.Fatalf("清單不帶設定:%s", b)
		}
	})
}

func TestRunnerSettingChange(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		svc, boss, alice, bob, _ := runnerEnv(t, st)
		now := model.Now().Time
		svc.Now = func() time.Time { return now }
		in := model.RunnerSettingInput{AgentID: "dev", RunnerEditable: editable(false, "sonnet"), BaseRevision: "ab12"}
		change := func(p *model.Principal, in model.RunnerSettingInput) error {
			return svc.ChangeRunnerSetting(p, "o1", testRunner, in)
		}
		state := func() []model.RunnerSettingChange {
			t.Helper()
			v, err := svc.GetRunnerSettings(inBrowser(alice), "o1", testRunner)
			if err != nil {
				t.Fatal(err)
			}
			return v.Changes
		}

		syncRunner(t, svc, alice, reported(false))
		wantCode(t, "本機沒允許", change(inBrowser(alice), in), 409)
		syncRunner(t, svc, alice, reported(true))
		wantCode(t, "組織管理員不能改", change(inBrowser(boss), in), 403)
		wantCode(t, "其他成員不能改", change(inBrowser(bob), in), 403)
		wantCode(t, "非網頁登入不能改", change(alice, in), 403)
		bad := in
		bad.Model = "--dangerously-skip-permissions"
		wantCode(t, "模型名稱不能像旗標", change(inBrowser(alice), bad), 400)
		bad = in
		bad.Effort = "extreme"
		wantCode(t, "推論強度", change(inBrowser(alice), bad), 400)
		bad = in
		bad.TimeoutMinutes = model.MaxRunnerTimeoutMinutes + 1
		wantCode(t, "逾時範圍", change(inBrowser(alice), bad), 400)
		bad = in
		bad.AgentID = "nobody"
		wantCode(t, "沒有這個角色", change(inBrowser(alice), bad), 404)
		bad = in
		bad.BaseRevision = "ffff"
		wantCode(t, "版本不對", change(inBrowser(alice), bad), 409)
		bad = in
		bad.AutoRun = true
		wantCode(t, "有工作資料夾不能遠端打開自動執行", change(inBrowser(alice), bad), 409)

		if err := change(inBrowser(alice), in); err != nil {
			t.Fatal(err)
		}
		wantCode(t, "上一筆還在等", change(inBrowser(alice), in), 409)
		res := syncRunner(t, svc, alice, reported(true))
		if len(res.Changes) != 1 || res.Changes[0].RunnerSettingInput != in {
			t.Fatalf("要交付:%+v", res.Changes)
		}
		id := res.Changes[0].ID
		if again := syncRunner(t, svc, alice, reported(true)); len(again.Changes) != 1 {
			t.Fatalf("回報結果之前重送:%+v", again.Changes)
		}
		done := syncRunner(t, svc, alice, reported(true, model.RunnerSettingResult{ID: id, Status: model.RunnerChangeApplied}))
		if len(done.Changes) != 0 || state()[0].Status != model.RunnerChangeApplied {
			t.Fatalf("套用後不再交付:%+v %+v", done.Changes, state())
		}

		// 本機關掉允許遠端:等待中的作廢,之後再打開也不套用
		if err := change(inBrowser(alice), in); err != nil {
			t.Fatal(err)
		}
		syncRunner(t, svc, alice, reported(false))
		if res := syncRunner(t, svc, alice, reported(true)); len(res.Changes) != 0 || state()[0].Reason != model.RunnerReasonRemoteOff {
			t.Fatalf("要作廢:%+v %+v", res.Changes, state())
		}

		// 過期
		if err := change(inBrowser(alice), in); err != nil {
			t.Fatal(err)
		}
		now = now.Add(2 * time.Minute)
		if res := syncRunner(t, svc, alice, reported(true)); len(res.Changes) != 0 || state()[0].Status != model.RunnerChangeExpired {
			t.Fatalf("過期不交付:%+v %+v", res.Changes, state())
		}
	})
}

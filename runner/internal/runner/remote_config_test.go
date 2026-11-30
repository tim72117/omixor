package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omixor-core/model"
	"omixor-core/service"
)

// configHost 回報之外,多了角色清單與記憶體裡的設定檔
type configHost struct {
	reportingHost
	files   map[string][]byte
	changes []model.RunnerSettingChange
}

func (h *configHost) Read(org, name string, v any) error {
	b, ok := h.files[org+"/"+name]
	if !ok {
		return fs.ErrNotExist
	}
	return json.Unmarshal(b, v)
}
func (h *configHost) Write(org, name string, v any) error {
	b, err := json.Marshal(v)
	h.files[org+"/"+name] = b
	return err
}
func (h *configHost) Agents(string) []model.Agent { return []model.Agent{{ID: "dev"}, {ID: "pm"}} }
func (h *configHost) ProtectedDirs() []string     { return nil }
func (h *configHost) Sync(org string, in service.RunnerSyncInput) (*service.RunnerSyncResult, error) {
	res, err := h.reportingHost.Sync(org, in)
	if res != nil {
		res.Changes = h.changes
	}
	return res, err
}

// newConfigRunner dev 有工作資料夾與 Bash、pm 沒有,自動執行都關著;允許遠端
func newConfigRunner(t *testing.T) (*Runner, *configHost, string) {
	t.Helper()
	h := &configHost{reportingHost: reportingHost{allowed: true}, files: map[string][]byte{}}
	r := New(h, Deps{Logf: func(string, ...any) {}})
	dir := t.TempDir()
	for id, c := range map[string]Config{"dev": {Workdir: dir, AllowBash: true}, "pm": {}} {
		if _, err := r.SaveConfig("o1", id, c); err != nil {
			t.Fatal(err)
		}
	}
	return r, h, dir
}

func cfgOf(t *testing.T, r *Runner, id string) Config {
	t.Helper()
	f, err := r.LoadConfig("o1")
	if err != nil {
		t.Fatal(err)
	}
	return f.Agents[id]
}

func change(t *testing.T, r *Runner, id, agent string, e model.RunnerEditable) model.RunnerSettingChange {
	t.Helper()
	f, err := r.LoadConfig("o1")
	if err != nil {
		t.Fatal(err)
	}
	cur, ok := f.Agents[agent]
	return model.RunnerSettingChange{ID: id, RunnerSettingInput: model.RunnerSettingInput{AgentID: agent, RunnerEditable: e, BaseRevision: revision(cur, ok)}}
}

func TestRemoteChangeOnlyEditsAllowedFields(t *testing.T) {
	r, _, dir := newConfigRunner(t)
	res := r.applyChange("o1", change(t, r, "c1", "dev", model.RunnerEditable{Model: "opus", Effort: "high", TimeoutMinutes: 5}), true)
	if got := cfgOf(t, r, "dev"); res.Status != model.RunnerChangeApplied ||
		got != (Config{Model: "opus", Effort: "high", TimeoutMinutes: 5, Workdir: filepath.Clean(dir), AllowBash: true}) {
		t.Fatalf("%+v %+v", res, got)
	}
	// 沒有工作資料夾的角色可以從遠端打開自動執行
	res = r.applyChange("o1", change(t, r, "c2", "pm", model.RunnerEditable{AutoRun: true, TimeoutMinutes: 30}), true)
	if res.Status != model.RunnerChangeApplied || !cfgOf(t, r, "pm").AutoRun {
		t.Fatalf("%+v", res)
	}
}

// server 被竄改也一樣:本機自己拒絕
func TestRemoteChangeRejectedLocally(t *testing.T) {
	r, _, _ := newConfigRunner(t)
	ok := model.RunnerEditable{Model: "opus", TimeoutMinutes: 30}
	enable := model.RunnerEditable{AutoRun: true, TimeoutMinutes: 30}
	for name, c := range map[string]struct {
		agent  string
		e      model.RunnerEditable
		remote bool
		reason string
	}{
		"本機沒允許":       {"pm", ok, false, model.RunnerReasonRemoteOff},
		"模型像旗標":       {"pm", model.RunnerEditable{Model: "--dangerously-skip-permissions", TimeoutMinutes: 30}, true, model.RunnerReasonInvalid},
		"推論強度":        {"pm", model.RunnerEditable{Effort: "x", TimeoutMinutes: 30}, true, model.RunnerReasonInvalid},
		"逾時太長":        {"pm", model.RunnerEditable{TimeoutMinutes: 100000}, true, model.RunnerReasonInvalid},
		"沒有這個角色":      {"ghost", enable, true, model.RunnerReasonInvalid},
		"有資料夾的打開自動執行": {"dev", enable, true, model.RunnerReasonLocalOnly},
	} {
		before := cfgOf(t, r, c.agent)
		res := r.applyChange("o1", change(t, r, "x", c.agent, c.e), c.remote)
		if res.Status != model.RunnerChangeRejected || res.Reason != c.reason || cfgOf(t, r, c.agent) != before {
			t.Fatalf("%s:%+v %+v", name, res, cfgOf(t, r, c.agent))
		}
	}
}

// 本機在那之後改過:不覆蓋;重送同一個修改不會蓋掉之後的本機修改;結果送到之前一直帶著
func TestRemoteChangeConflictAndRedelivery(t *testing.T) {
	r, h, _ := newConfigRunner(t)
	stale := change(t, r, "c1", "pm", model.RunnerEditable{Model: "opus", TimeoutMinutes: 30})
	if _, err := r.SaveConfig("o1", "pm", Config{Model: "haiku"}); err != nil {
		t.Fatal(err)
	}
	h.changes = []model.RunnerSettingChange{stale}
	if err := r.SyncOnce(context.Background(), "o1"); err != nil {
		t.Fatal(err)
	}
	h.err = errors.New("offline")
	_ = r.SyncOnce(context.Background(), "o1")
	h.err, h.changes = nil, nil
	_ = r.SyncOnce(context.Background(), "o1")
	last := h.got[len(h.got)-1]
	if len(last.SettingResults) != 1 || last.SettingResults[0].Status != model.RunnerChangeConflict || cfgOf(t, r, "pm").Model != "haiku" {
		t.Fatalf("%+v %+v", last.SettingResults, cfgOf(t, r, "pm"))
	}
	_ = r.SyncOnce(context.Background(), "o1")
	if got := h.got[len(h.got)-1].SettingResults; len(got) != 0 {
		t.Fatalf("送到的不重送:%+v", got)
	}

	h.changes = []model.RunnerSettingChange{change(t, r, "c2", "pm", model.RunnerEditable{Model: "sonnet", TimeoutMinutes: 30})}
	_ = r.SyncOnce(context.Background(), "o1")
	local := cfgOf(t, r, "pm")
	local.Model = "haiku" // 改回原樣(版本和提出時一樣)
	if _, err := r.SaveConfig("o1", "pm", local); err != nil {
		t.Fatal(err)
	}
	_ = r.SyncOnce(context.Background(), "o1")
	if cfgOf(t, r, "pm").Model != "haiku" {
		t.Fatal("處理過的修改重送時不能再套用")
	}
}

func TestSettingsReportHidesHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	if got := shortHome(filepath.Join(home, "p")); got != "~"+string(filepath.Separator)+"p" {
		t.Fatal(got)
	}
	r, _, dir := newConfigRunner(t)
	rep := *r.settingsReport("o1")
	if len(rep) != 2 || rep[0].AgentID != "dev" || !rep[0].AllowBash || rep[0].Revision == "" || rep[0].TimeoutMinutes != 30 || !strings.HasSuffix(rep[0].Workdir, filepath.Base(dir)) {
		t.Fatalf("%+v", rep)
	}
}

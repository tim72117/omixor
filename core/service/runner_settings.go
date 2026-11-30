package service

// runner_settings.go omixor-runner 的角色設定:回報、網頁讀取與修改。
//
//	讀取:runner 的擁有者或組織管理員(工作資料夾路徑只給這些人;清單與紀錄裡沒有設定)
//	修改:只有擁有者(組織管理員也不行:那是別人的電腦),只有 model.RunnerEditable 的欄位,那台要在本機允許遠端、在線
//	兩者都只收瀏覽器登入(角色憑證、OAuth、CLI token 都不行)
//	套用:跟著 runner 的回報走。server 記一筆 pending,回報時交給 runner,runner 檢查後回報結果;
//	      超過期限沒回覆算 expired。runner 的檢查才是最後一道(這裡的檢查只是早點告訴使用者)

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"omixor-core/model"
	"omixor-core/redact"
	"omixor-core/rnd"
	"omixor-core/store"
)

const (
	runnerChangeKeep  = 10 * time.Minute // 有結果的修改保留多久給畫面顯示
	maxRunnerSettings = 200              // 一台最多收幾個角色的設定
)

var runnerRevisionRe = regexp.MustCompile(`^[0-9a-f]{1,64}$`)

// RunnerSettingsView 一台 runner 的角色設定
type RunnerSettingsView struct {
	Supported     bool                        `json:"supported"` // false = 沒有回報設定(舊版 runner)
	Online        bool                        `json:"online"`
	RemoteControl bool                        `json:"remoteControl"`
	IsOwner       bool                        `json:"isOwner"`
	Agents        []model.RunnerAgentSetting  `json:"agents"`
	Changes       []model.RunnerSettingChange `json:"changes"`
}

// sanitizeRunnerSettings 回報的設定當作不可信:去控制字元、限長、路徑遮蔽像機密的部分
func sanitizeRunnerSettings(in *[]model.RunnerAgentSetting) *[]model.RunnerAgentSetting {
	if in == nil {
		return nil
	}
	out, seen := []model.RunnerAgentSetting{}, map[string]bool{}
	for _, a := range *in {
		a.AgentID = runnerText(a.AgentID, 80)
		if a.AgentID == "" || seen[a.AgentID] || len(out) >= maxRunnerSettings {
			continue
		}
		seen[a.AgentID] = true
		a.Model, a.Effort = runnerText(a.Model, 80), runnerText(a.Effort, 20)
		a.TimeoutMinutes = min(max(a.TimeoutMinutes, 0), model.MaxRunnerTimeoutMinutes)
		a.Workdir = redact.Cap(redact.Path(a.Workdir), 300)
		if !runnerRevisionRe.MatchString(a.ApprovedRole) {
			a.ApprovedRole = ""
		}
		if !runnerRevisionRe.MatchString(a.Revision) {
			a.Revision = ""
		}
		out = append(out, a)
	}
	return &out
}

// currentRunnerSettings 套上 runner 的結果與期限:pending 過期變 expired,有結果的過一陣子丟掉。不改傳入的 slice
func currentRunnerSettings(list []model.RunnerSettingChange, results []model.RunnerSettingResult, now time.Time) []model.RunnerSettingChange {
	byID := map[string]model.RunnerSettingResult{}
	for _, r := range results {
		switch r.Status {
		case model.RunnerChangeApplied, model.RunnerChangeConflict:
			byID[r.ID] = model.RunnerSettingResult{ID: r.ID, Status: r.Status}
		case model.RunnerChangeRejected:
			switch r.Reason {
			case model.RunnerReasonRemoteOff, model.RunnerReasonLocalOnly, model.RunnerReasonInvalid:
			default:
				r.Reason = model.RunnerReasonFailed
			}
			byID[r.ID] = r
		}
	}
	out := []model.RunnerSettingChange{}
	for _, c := range list {
		if r, ok := byID[c.ID]; ok {
			c.Status, c.Reason = r.Status, r.Reason
		}
		if c.Status == model.RunnerChangePending && !c.At.After(now.Add(-runnerCommandTTL)) {
			c.Status = model.RunnerChangeExpired
		}
		if c.Status != model.RunnerChangePending && !c.At.After(now.Add(-runnerChangeKeep)) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// settleRunnerSettings 回報時處理設定修改,回傳要交給這台的那些
func (s *Service) settleRunnerSettings(org, id string, in RunnerSyncInput, now time.Time) ([]model.RunnerSettingChange, error) {
	var deliver []model.RunnerSettingChange
	err := s.Store.UpdateRunnerChanges(org, id, func(r model.RunnerRecord) ([]model.RunnerSettingChange, error) {
		deliver = nil
		list := currentRunnerSettings(r.Changes, in.SettingResults, now)
		for i := range list {
			switch {
			case list[i].Status != model.RunnerChangePending:
			case !in.RemoteControl: // 本機關掉了:作廢,免得之後再打開時突然套用
				list[i].Status, list[i].Reason = model.RunnerChangeRejected, model.RunnerReasonRemoteOff
			case in.Settings != nil:
				deliver = append(deliver, list[i])
			}
		}
		return list, nil
	})
	return deliver, err
}

// browserRunner 網頁上讀寫設定的共同檢查,回傳呼叫者與那台 runner
func (s *Service) browserRunner(p *model.Principal, org, runnerID string) (runnerCaller, *model.RunnerRecord, error) {
	c, err := s.runnerCaller(p, org)
	if err != nil {
		return c, nil, err
	}
	if !p.Browser {
		return c, nil, fail(403, "runner 的角色設定只能在網頁上查看與修改")
	}
	r, err := s.Store.GetRunner(org, runnerID)
	if errors.Is(err, store.ErrNotFound) {
		return c, nil, fail(404, "找不到這台 runner")
	}
	return c, r, err
}

// GetRunnerSettings 一台 runner 的角色設定與最近的修改
func (s *Service) GetRunnerSettings(p *model.Principal, org, runnerID string) (*RunnerSettingsView, error) {
	c, r, err := s.browserRunner(p, org, runnerID)
	if err != nil {
		return nil, err
	}
	if !c.controls(*r) {
		return nil, fail(403, "只有這台 runner 的擁有者或組織管理員看得到它的角色設定")
	}
	now := s.now()
	v := &RunnerSettingsView{Supported: r.Settings != nil, Online: runnerOnline(*r, now), RemoteControl: r.RemoteControl, IsOwner: c.owns(*r),
		Agents: []model.RunnerAgentSetting{}, Changes: currentRunnerSettings(r.Changes, nil, now)}
	if r.Settings != nil {
		v.Agents = *r.Settings
	}
	return v, nil
}

// runnerSettingOf 回報裡這個角色的設定;沒列到 = 沒設定過
func runnerSettingOf(r model.RunnerRecord, agentID string) model.RunnerAgentSetting {
	if r.Settings != nil {
		for _, a := range *r.Settings {
			if a.AgentID == agentID {
				return a
			}
		}
	}
	return model.RunnerAgentSetting{AgentID: agentID, RunnerEditable: model.RunnerEditable{TimeoutMinutes: model.DefaultRunnerTimeoutMinutes}}
}

// checkRunnerChange 這筆修改現在能不能下(在鎖住的紀錄上判斷)
func checkRunnerChange(r model.RunnerRecord, pending []model.RunnerSettingChange, in model.RunnerSettingInput, now time.Time) error {
	switch {
	case !runnerOnline(r, now):
		return fail(409, "這台 runner 目前離線")
	case r.Settings == nil:
		return fail(409, "這台 runner 沒有回報角色設定(要更新 omixor-runner)")
	case !r.RemoteControl:
		return fail(409, "這台電腦沒有打開允許遠端(要在那台電腦執行 omixor-runner config remote on)")
	}
	for _, c := range pending {
		if c.AgentID == in.AgentID && c.Status == model.RunnerChangePending {
			return fail(409, "上一次修改還在等 runner 套用,請稍等")
		}
	}
	cur := runnerSettingOf(r, in.AgentID)
	switch {
	case cur.Revision != in.BaseRevision:
		return fail(409, "那台電腦上的設定已經變了,請重新整理後再改")
	case cur.RunnerEditable == in.RunnerEditable:
		return fail(400, "沒有任何改動")
	case model.RunnerEnableNeedsLocal(cur.Workdir, cur.AutoRun, in.AutoRun):
		return fail(409, "這個角色有工作資料夾(檔案工具),自動執行只能在那台電腦打開:omixor-runner config agent %s --auto on", in.AgentID)
	}
	return nil
}

// ChangeRunnerSetting 網頁改一台 runner 上一個角色的設定(規則見檔頭)
func (s *Service) ChangeRunnerSetting(p *model.Principal, org, runnerID string, in model.RunnerSettingInput) error {
	c, r, err := s.browserRunner(p, org, runnerID)
	if err != nil {
		return err
	}
	if !c.owns(*r) {
		return fail(403, "只有這台 runner 的擁有者可以改它的角色設定")
	}
	in.Model, in.Effort = strings.TrimSpace(in.Model), strings.TrimSpace(in.Effort)
	if err := in.RunnerEditable.Validate(); err != nil {
		return fail(400, "設定值不合法(模型名稱、推論強度,或逾時要在 1–%d 分鐘)", model.MaxRunnerTimeoutMinutes)
	}
	agents, err := s.Store.ListAgents(org)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(agents, func(g model.Agent) bool { return g.ID == in.AgentID }) {
		return fail(404, "找不到角色 %s", in.AgentID)
	}
	id, err := rnd.URLSafe(12)
	if err != nil {
		return err
	}
	now := s.now()
	err = s.Store.UpdateRunnerChanges(org, r.ID, func(locked model.RunnerRecord) ([]model.RunnerSettingChange, error) {
		list := currentRunnerSettings(locked.Changes, nil, now)
		if err := checkRunnerChange(locked, list, in, now); err != nil {
			return nil, err
		}
		list = slices.DeleteFunc(list, func(c model.RunnerSettingChange) bool { return c.AgentID == in.AgentID })
		return append(list, model.RunnerSettingChange{ID: id, RunnerSettingInput: in, At: model.Time{Time: now}, Status: model.RunnerChangePending}), nil
	})
	if err != nil {
		return err
	}
	s.Audit(p, "runner.settings", org, map[string]any{"runner": r.ID, "agent": in.AgentID,
		"autoRun": in.AutoRun, "model": in.Model, "effort": in.Effort, "timeoutMinutes": in.TimeoutMinutes})
	return nil
}

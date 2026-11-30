package runner

// remote_config.go 角色設定的回報,以及套用網頁下的修改。
//
// server 的檢查不算數,這裡自己把關(server 被竄改也一樣):
//   - 本機沒有打開允許遠端(config remote on)就什麼都不套用
//   - 只套用 model.RunnerEditable 的四個欄位:工作資料夾、allowBash 永遠以本機的檔案為準
//   - 模型名稱(不能長得像旗標)、推論強度、逾時範圍重新檢查
//   - 有工作資料夾的角色不能從遠端打開自動執行(model.RunnerEnableNeedsLocal)
//   - 修改要帶看到的設定版本;本機在那之後改過就不套用(conflict),不覆蓋
//   - 同一個修改 ID 只處理一次:server 重送時回同樣的結果,不會蓋掉之後在本機做的修改

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"omixor-core/model"
)

const handledChangesMax = 100

// editable 這份設定裡網頁看得到也能改的欄位(逾時沒設定當預設值)
func (c Config) editable() model.RunnerEditable {
	if c.TimeoutMinutes <= 0 {
		c.TimeoutMinutes = defaultTimeout
	}
	return model.RunnerEditable{AutoRun: c.AutoRun, Model: c.Model, Effort: c.Effort, TimeoutMinutes: c.TimeoutMinutes}
}

// revision 整份設定(含工作資料夾與 allowBash)的版本;沒設定過是空字串
func revision(c Config, exists bool) string {
	if !exists {
		return ""
	}
	b, _ := json.Marshal(c)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// shortHome 回報前把家目錄換成 ~(不把這台電腦的使用者名稱送出去)
func shortHome(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || p == "" || home == "" || home == string(filepath.Separator) || !within(p, home) {
		return p
	}
	return "~" + strings.TrimPrefix(p, home)
}

// settingsReport 回報用的角色設定(依角色 id 排序);讀不到回 nil(這次不回報)
func (r *Runner) settingsReport(org string) *[]model.RunnerAgentSetting {
	f, err := r.LoadConfig(org)
	if err != nil {
		return nil
	}
	out := []model.RunnerAgentSetting{}
	for id, c := range f.Agents {
		out = append(out, model.RunnerAgentSetting{AgentID: id, RunnerEditable: c.editable(),
			Workdir: shortHome(c.Workdir), AllowBash: c.AllowBash, Revision: revision(c, true), ApprovedRole: c.ApprovedRole})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	return &out
}

// applyChange 檢查並套用一筆修改,回傳結果
func (r *Runner) applyChange(org string, ch model.RunnerSettingChange, remoteAllowed bool) model.RunnerSettingResult {
	res := model.RunnerSettingResult{ID: ch.ID, Status: model.RunnerChangeRejected}
	if !remoteAllowed {
		res.Reason = model.RunnerReasonRemoteOff
		return res
	}
	agents := r.host.Agents(org)
	switch {
	case len(agents) == 0: // 讀不到角色清單
		res.Reason = model.RunnerReasonFailed
		return res
	case ch.RunnerEditable.Validate() != nil, !slices.ContainsFunc(agents, func(g model.Agent) bool { return g.ID == ch.AgentID }):
		res.Reason = model.RunnerReasonInvalid
		return res
	}
	var saveErr error
	err := r.updateConfig(org, func(f ConfigFile) bool {
		cur, exists := f.Agents[ch.AgentID]
		switch {
		case cur.editable() == ch.RunnerEditable: // 已經是要的樣子(重開程式後 server 重送)
			res.Status = model.RunnerChangeApplied
		case revision(cur, exists) != ch.BaseRevision:
			res.Status = model.RunnerChangeConflict
		case model.RunnerEnableNeedsLocal(cur.Workdir, cur.AutoRun, ch.AutoRun):
			res.Reason = model.RunnerReasonLocalOnly
		default:
			next := cur
			next.AutoRun, next.Model, next.Effort, next.TimeoutMinutes = ch.AutoRun, ch.Model, ch.Effort, ch.TimeoutMinutes
			if next, saveErr = Normalize(next, r.host.ProtectedDirs()); saveErr != nil {
				return false
			}
			f.Agents[ch.AgentID] = next
			res.Status = model.RunnerChangeApplied
			return true
		}
		return false
	})
	if err == nil {
		err = saveErr
	}
	if err != nil {
		r.deps.Logf("套用網頁的角色設定(%s)失敗:%v", ch.AgentID, err)
		res.Status, res.Reason = model.RunnerChangeRejected, model.RunnerReasonFailed
	}
	return res
}

// applyChanges 處理 server 交付的修改,結果排進下次回報
func (r *Runner) applyChanges(org string, changes []model.RunnerSettingChange) {
	rep, ok := r.host.(Reporter)
	if !ok || len(changes) == 0 {
		return
	}
	applied := false
	for _, ch := range changes {
		r.st.mu.Lock()
		res, seen := r.st.handled[ch.ID]
		r.st.mu.Unlock()
		if !seen {
			res = r.applyChange(org, ch, rep.RemoteStartAllowed())
			r.deps.Logf("網頁修改角色 %s 的設定:%s %s", ch.AgentID, res.Status, res.Reason)
			applied = applied || res.Status == model.RunnerChangeApplied
		}
		r.st.mu.Lock()
		if r.st.handled == nil || len(r.st.handled) >= handledChangesMax {
			r.st.handled = map[string]model.RunnerSettingResult{}
		}
		r.st.handled[ch.ID] = res
		if r.st.results == nil {
			r.st.results = map[string][]model.RunnerSettingResult{}
		}
		if !slices.Contains(r.st.results[org], res) {
			r.st.results[org] = append(r.st.results[org], res)
		}
		r.st.mu.Unlock()
	}
	if applied {
		r.host.Changed()
		r.Wake()
	}
}

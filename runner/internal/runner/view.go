package runner

import (
	"context"
	"sort"
)

// View 自動執行的畫面資料(console 的視圖 agent_runner;JSON 格式不變)
type View struct {
	Agents      []AgentRow `json:"agents"`
	ClaudeBin   string     `json:"claudeBin"`
	ClaudeFound bool       `json:"claudeFound"`
	// ClaudeLoggedIn claude 已登入(找到且 `claude auth status` 回報已登入);ClaudeLoginChecking 還沒確認(檢查中、逾時、不支援);
	// ClaudeLoginHint 找到但未登入時給畫面的說明
	ClaudeLoggedIn      bool     `json:"claudeLoggedIn"`
	ClaudeLoginChecking bool     `json:"claudeLoginChecking"`
	ClaudeLoginHint     string   `json:"claudeLoginHint,omitempty"`
	Current             *Current `json:"current"`
	Efforts             []string `json:"efforts"`
	Error               string   `json:"error,omitempty"`
	History             []Record `json:"history"`
	LastError           string   `json:"lastError,omitempty"`
	Loop                bool     `json:"loop"`
	Org                 string   `json:"org"`
	// Disabled 系統設定關掉了「自動執行」:不領新任務(進行中的做完);DisabledReason 給畫面的說明
	Disabled       bool   `json:"disabled"`
	DisabledReason string `json:"disabledReason,omitempty"`
}

// AgentRow 一個角色與它的設定
type AgentRow struct {
	Active bool   `json:"active"`
	Config Config `json:"config"`
	ID     string `json:"id"`
	Name   string `json:"name"`
}

// Status 組畫面資料(只讀設定檔、日誌檔與快取;登入狀態不阻塞,過期時背景更新後 Host.Changed)
func (r *Runner) Status(org string) View {
	v := View{Org: org, Agents: []AgentRow{}, History: []Record{}, Efforts: Efforts}
	if !r.host.FeatureEnabled(org) {
		v.Disabled = true
		v.DisabledReason = "「自動執行」在系統設定裡關閉了:不會再領新的任務(進行中的會做完),角色的設定都保留,打開後照原本的設定繼續。"
	}
	bin := r.deps.Find()
	v.ClaudeBin, v.ClaudeFound = bin, bin != ""
	if bin != "" {
		switch r.loginForView(bin) {
		case loginIn:
			v.ClaudeLoggedIn = true
		case loginOut:
			v.ClaudeLoginHint = LoginOutHint
		default:
			v.ClaudeLoginChecking = true
		}
	}
	cfg, err := r.LoadConfig(org)
	if err != nil {
		v.Error = err.Error()
	}
	for _, g := range r.host.Agents(org) {
		c, ok := cfg.Agents[g.ID]
		if !ok || c.TimeoutMinutes <= 0 {
			c.TimeoutMinutes = defaultTimeout
		}
		v.Agents = append(v.Agents, AgentRow{Active: g.Active, Config: c, ID: g.ID, Name: g.Name})
	}
	r.seedHistory(org)
	st := &r.st
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.current != nil {
		cur := *st.current
		v.Current = &cur
	}
	v.History = append(v.History, st.history...)
	v.LastError, v.Loop = st.lastError, st.loop
	return v
}

// seedHistory 第一次看某組織時,把日誌檔裡最近的執行補進 history(重開程式後執行紀錄不會是空的);
// 已在記憶體裡的(同 RunID)不重複。讀不到日誌檔下次再試
func (r *Runner) seedHistory(org string) {
	s := &r.st
	s.mu.Lock()
	done := s.seeded[org]
	s.mu.Unlock()
	if done || org == "" {
		return
	}
	r.logMu.Lock()
	f, err := r.loadRunLogs(org)
	r.logMu.Unlock()
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seeded == nil {
		s.seeded = map[string]bool{}
	}
	s.seeded[org] = true
	have := map[string]bool{}
	for _, h := range s.history {
		have[h.RunID] = true
	}
	for _, l := range f.Runs {
		if !have[l.RunID] {
			rec := l.record()
			rec.Org = org
			s.history = append(s.history, rec)
		}
	}
	sort.SliceStable(s.history, func(i, j int) bool { return s.history[i].StartedAt.After(s.history[j].StartedAt.Time) })
	if len(s.history) > historyMax {
		s.history = s.history[:historyMax]
	}
}

// History 這個組織最近的執行紀錄(最新的在前;第一次會從日誌檔補回,不碰網路與 claude)
func (r *Runner) History(org string) []Record {
	r.seedHistory(org)
	r.st.mu.Lock()
	defer r.st.mu.Unlock()
	var out []Record
	for _, h := range r.st.history {
		if h.Org == org || h.Org == "" {
			out = append(out, h)
		}
	}
	return out
}

// LoginStatus 同步檢查 claude:有沒有找到、是不是已登入;沒登入或無法確認時 hint 是說明(給 status 指令用,畫面用 Status 不阻塞的版本)
func (r *Runner) LoginStatus(ctx context.Context) (bin string, loggedIn bool, hint string) {
	bin = r.deps.Find()
	if bin == "" {
		return "", false, noClaudeError
	}
	msg := notLoggedInBlock(r.ensureLoggedIn(ctx, bin))
	return bin, msg == "", msg
}

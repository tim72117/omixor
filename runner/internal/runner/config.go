package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"omixor-core/model"
)

// Config 一個角色的自動執行設定(欄位依字母順序)
type Config struct {
	AllowBash      bool   `json:"allowBash"`
	AutoRun        bool   `json:"autoRun"`
	Effort         string `json:"effort"`
	Model          string `json:"model"`
	TimeoutMinutes int    `json:"timeoutMinutes"`
	Workdir        string `json:"workdir"`
	// ApprovedRole 擁有者在這台核可過的角色定義版本(RoleDigest;見 gate.go)
	ApprovedRole string `json:"approvedRole,omitempty"`
}

// ConfigFile agent-runner.json 的內容
type ConfigFile struct {
	Agents map[string]Config `json:"agents"`
}

// Current 目前在跑的任務
type Current struct {
	AgentID    string     `json:"agentId"`
	AgentName  string     `json:"agentName"`
	LastOutput string     `json:"lastOutput"`
	Org        string     `json:"org"`
	StartedAt  model.Time `json:"startedAt"`
	TaskID     string     `json:"taskId"`
	Title      string     `json:"title"`
}

// Record 一筆執行紀錄;Outcome 是 done、blocked(含 Claude 自己回報的 blocked 與人工停止)、error(Claude 執行失敗,任務已回報 blocked)
type Record struct {
	AgentID         string     `json:"agentId"`
	AgentName       string     `json:"agentName"`
	CostUSD         float64    `json:"costUsd"`
	DurationSeconds int        `json:"durationSeconds"`
	Error           string     `json:"error,omitempty"`
	FinishedAt      model.Time `json:"finishedAt"`
	Outcome         string     `json:"outcome"`
	StartedAt       model.Time `json:"startedAt"`
	TaskID          string     `json:"taskId"`
	Title           string     `json:"title"`
	// 執行日誌的摘要(完整日誌用 Log 取,見 runlog.go)
	EntryCount  int    `json:"entryCount"`
	ReportedBy  string `json:"reportedBy"` // role、runner 或空(不知道)
	RunID       string `json:"runId"`
	ServerCalls int    `json:"serverCalls"`
	ToolCalls   int    `json:"toolCalls"`
	// Org 這筆屬於哪個組織(紀錄是整台一份,非管理員的畫面只列目前組織的;不輸出)
	Org string `json:"-"`
}

const (
	// ConfigFileName 設定文件名稱(Store 的 name)
	ConfigFileName = "agent-runner.json"
	// Feature 系統設定裡「自動執行」的功能 key(見 core/model/features.go)
	Feature = "automation.runner"

	historyMax       = 20
	defaultTimeout   = model.DefaultRunnerTimeoutMinutes
	maxTimeout       = model.MaxRunnerTimeoutMinutes // 不超過核心的租約總長(MaxLeaseTotal)
	resultMaxRunes   = 4000
	outputMaxRunes   = 600
	errorMaxRunes    = 500
	claimRetryAfter  = 5 * time.Minute // 領取失敗(不是 409)的任務這段時間內不再試
	mcpConnectWaitMs = 15000           // 第一輪前最多等 omixor 的 MCP 連線這麼久(毫秒)
)

// Efforts 推論強度(空白 = CLI 預設)
var Efforts = model.RunnerEfforts

// fileTools 有工作資料夾時給的檔案工具(allowBash 再加 Bash)
var fileTools = []string{"Read", "Glob", "Grep", "Edit", "Write"}

// fileRules 檔案工具放行的範圍:只有工作目錄(= 工作資料夾)底下。Read 規則同時管 Glob、Grep,Edit 規則同時管 Write。
// 用相對的 ./** 就不用把資料夾路徑寫進規則(路徑裡的逗號、括號、萬用字元不會被誤解)。
// 搭配 --permission-mode dontAsk:規則以外的一律拒絕(含指到資料夾外的符號連結)。不能改回裸工具名稱,那樣整台電腦都讀寫得到
var fileRules = []string{"Read(./**)", "Edit(./**)"}

// LoadConfig 讀組織的自動執行設定(沒有檔案是空的)
func (r *Runner) LoadConfig(org string) (ConfigFile, error) {
	f := ConfigFile{Agents: map[string]Config{}}
	if org == "" {
		return f, nil
	}
	if err := r.host.Read(org, ConfigFileName, &f); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ConfigFile{Agents: map[string]Config{}}, err
	}
	if f.Agents == nil {
		f.Agents = map[string]Config{}
	}
	return f, nil
}

// SaveConfig 存某角色的設定(先過 Normalize);回傳存下的樣子
func (r *Runner) SaveConfig(org, agentID string, c Config) (Config, error) {
	c, err := Normalize(c, r.host.ProtectedDirs())
	if err != nil {
		return c, err
	}
	return c, r.updateConfig(org, func(f ConfigFile) bool {
		f.Agents[agentID] = c
		return true
	})
}

// updateConfig 讀出整份設定交給 change,change 回 true 才寫回(同一程序內序列化)
func (r *Runner) updateConfig(org string, change func(ConfigFile) bool) error {
	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()
	f, err := r.LoadConfig(org)
	if err != nil || !change(f) {
		return err
	}
	return r.host.Write(org, ConfigFileName, f)
}

// Normalize 檢查並補預設值(存檔前、執行前都要過)。protected 是工作資料夾不能包住的資料夾
func Normalize(c Config, protected []string) (Config, error) {
	c.Model = strings.TrimSpace(c.Model)
	c.Effort = strings.TrimSpace(c.Effort)
	c.Workdir = strings.TrimSpace(c.Workdir)
	if !model.ValidRunnerModel(c.Model) {
		return c, UserError{"模型名稱不對:" + c.Model + "(opus、sonnet、haiku 或完整 id)"}
	}
	if !model.ValidRunnerEffort(c.Effort) {
		return c, UserError{"推論強度必須是 " + strings.Join(Efforts, "、") + " 之一"}
	}
	if c.TimeoutMinutes <= 0 {
		c.TimeoutMinutes = defaultTimeout
	}
	if c.TimeoutMinutes > maxTimeout {
		return c, UserError{fmt.Sprintf("逾時最多 %d 分鐘", maxTimeout)}
	}
	if c.Workdir != "" {
		if !filepath.IsAbs(c.Workdir) {
			return c, UserError{"工作資料夾要是絕對路徑:" + c.Workdir}
		}
		c.Workdir = filepath.Clean(c.Workdir)
		st, err := os.Stat(c.Workdir)
		if err != nil || !st.IsDir() {
			return c, UserError{"工作資料夾不存在:" + c.Workdir}
		}
		if p := overlapsProtected(c.Workdir, protected); p != "" {
			return c, UserError{"工作資料夾不能包含或位在 omixor 的資料或憑證資料夾(" + p + "),請另外選專案資料夾"}
		}
	}
	if c.AllowBash && c.Workdir == "" {
		c.AllowBash = false // 沒有工作資料夾不開任何工具
	}
	return c, nil
}

// within p 在 dir 底下(或就是 dir)
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// overlapsProtected 工作資料夾和哪個受保護資料夾重疊(包住它,或在它裡面);都解開符號連結後比。沒有回空字串
func overlapsProtected(workdir string, protected []string) string {
	real := realPath(workdir)
	for _, p := range protected {
		if p == "" {
			continue
		}
		if rp := realPath(p); within(rp, real) || within(real, rp) {
			return p
		}
	}
	return ""
}

// realPath 解開符號連結後的路徑;還不存在的部分原樣接在解開後的上層資料夾後面
func realPath(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(realPath(parent), filepath.Base(p))
}

// DefaultProtectedDirs 宿主的 ProtectedDirs 可以用:omixor 的設定與憑證資料夾(~/.config/omixor、OMIXOR_CONFIG_DIR)
// 加上宿主自己的資料資料夾
func DefaultProtectedDirs(extra ...string) []string {
	var out []string
	if d := os.Getenv("OMIXOR_CONFIG_DIR"); d != "" {
		out = append(out, d)
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".config", "omixor"))
	}
	return append(out, extra...)
}

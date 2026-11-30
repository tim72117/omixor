package model

// runner_settings.go omixor-runner 的角色設定:回報、網頁的修改與結果。server 與 runner 共用同一套檢查。
//
// 網頁(只有 runner 的擁有者)能改的只有 RunnerEditable;工作資料夾與 allowBash 只回報、只能在那台電腦改。
// runner 收到修改後自己再檢查一次(本機有沒有允許遠端、欄位合不合法、版本對不對),不採信 server。

import (
	"errors"
	"regexp"
	"slices"
)

const (
	// DefaultRunnerTimeoutMinutes 沒設定過的角色的逾時
	DefaultRunnerTimeoutMinutes = 30
	// MaxRunnerTimeoutMinutes 逾時上限;不超過任務租約總長
	MaxRunnerTimeoutMinutes = 8 * 60
	maxRunnerModelLen       = 80
)

// RunnerEfforts 推論強度(空白 = CLI 預設)
var RunnerEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// 開頭一定是英數:模型名稱會成為 claude 的參數值,不能長得像另一個旗標
var runnerModelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-\[\]]*$`)

// ValidRunnerModel 模型名稱(空白 = CLI 預設)
func ValidRunnerModel(m string) bool {
	return m == "" || (len(m) <= maxRunnerModelLen && runnerModelRe.MatchString(m))
}

// ValidRunnerEffort 推論強度(空白 = CLI 預設)
func ValidRunnerEffort(e string) bool { return e == "" || slices.Contains(RunnerEfforts, e) }

// RunnerEditable 網頁可以改的欄位
type RunnerEditable struct {
	AutoRun        bool   `json:"autoRun"`
	Model          string `json:"model"`
	Effort         string `json:"effort"`
	TimeoutMinutes int    `json:"timeoutMinutes"`
}

// Validate 遠端修改的值(逾時一定要給)
func (e RunnerEditable) Validate() error {
	switch {
	case !ValidRunnerModel(e.Model):
		return errors.New("invalid model name")
	case !ValidRunnerEffort(e.Effort):
		return errors.New("invalid effort")
	case e.TimeoutMinutes < 1 || e.TimeoutMinutes > MaxRunnerTimeoutMinutes:
		return errors.New("timeout out of range")
	}
	return nil
}

// RunnerAgentSetting 一個角色在那台電腦上的設定。沒列到的角色 = 沒設定過(手動、CLI 預設、只用 omixor 工具)
type RunnerAgentSetting struct {
	AgentID string `json:"agentId"`
	RunnerEditable
	Workdir   string `json:"workdir"`
	AllowBash bool   `json:"allowBash"`
	// Revision runner 算的設定版本(沒設定過是空字串);修改要帶看到的版本,本機改過就不套用
	Revision string `json:"revision"`
	// ApprovedRole 那台電腦核可過的角色定義版本(RoleDigest;空 = 沒核可過)
	ApprovedRole string `json:"approvedRole,omitempty"`
}

// RunnerEnableNeedsLocal 遠端把自動執行打開時,有工作資料夾(= 有檔案工具,可能有 Bash)的角色只能在本機打開:
// 自動執行是持續有效的授權,之後任何排進來的任務都會不經人工地拿到那些權限
func RunnerEnableNeedsLocal(workdir string, current, want bool) bool {
	return want && !current && workdir != ""
}

// 一筆設定修改的狀態
const (
	RunnerChangePending  = "pending"
	RunnerChangeApplied  = "applied"
	RunnerChangeConflict = "conflict" // 那台電腦的設定在這之前改過了,沒有套用
	RunnerChangeRejected = "rejected" // runner 拒絕,原因見 Reason
	RunnerChangeExpired  = "expired"  // runner 沒有在期限內回覆
)

// rejected 的原因
const (
	RunnerReasonRemoteOff = "remoteOff" // 本機沒有打開允許遠端
	RunnerReasonLocalOnly = "localOnly" // 見 RunnerEnableNeedsLocal
	RunnerReasonInvalid   = "invalid"   // 欄位不合法或沒有這個角色
	RunnerReasonFailed    = "failed"    // 存檔失敗(細節只在那台電腦的輸出)
)

// RunnerSettingInput 修改一個角色的設定。BaseRevision 是提出時看到的版本
type RunnerSettingInput struct {
	AgentID string `json:"agentId"`
	RunnerEditable
	BaseRevision string `json:"baseRevision"`
}

// RunnerSettingChange server 記下、交給 runner 的一筆修改
type RunnerSettingChange struct {
	ID string `json:"id"`
	RunnerSettingInput
	At     Time   `json:"at"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// RunnerSettingResult runner 回報的處理結果
type RunnerSettingResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

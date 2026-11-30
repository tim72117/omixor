package model

// runner.go omixor-runner(在使用者自己電腦上的角色自動執行,runner/)回報給 server 的狀態與執行紀錄,以及網頁下給它的指令。
// 指令只有動作與任務編號。角色設定的遠端修改只有 RunnerEditable 的四個欄位(runner_settings.go):
// 沒有任何欄位能改那台電腦的指令路徑、工作資料夾、權限或工具白名單。

// RunnerLogEntry 執行日誌的一個項目;Status 是 ok 或 error(只有工具結果、伺服器呼叫、結束有)
type RunnerLogEntry struct {
	Args   string `json:"args,omitempty"`
	At     Time   `json:"at"`
	Kind   string `json:"kind"`
	Status string `json:"status,omitempty"`
	Text   string `json:"text,omitempty"`
	Tool   string `json:"tool,omitempty"`
}

// RunnerOutcomeRunning 還在執行中的紀錄的 Outcome(結束後是 done、blocked、error)
const RunnerOutcomeRunning = "running"

// RunnerRun 一筆執行紀錄。AgentID、AgentName、Title、RunnerID、RunnerName、Owner 是 server 填的(不採信 runner 送來的值);
// Error、Entries 只給 runner 的擁有者與組織管理員,其他人看到的是 DetailHidden
type RunnerRun struct {
	RunID           string  `json:"runId"`
	TaskID          string  `json:"taskId"`
	AgentID         string  `json:"agentId"`
	AgentName       string  `json:"agentName"`
	Title           string  `json:"title"`
	StartedAt       Time    `json:"startedAt"`
	FinishedAt      Time    `json:"finishedAt"`
	Outcome         string  `json:"outcome"`
	ReportedBy      string  `json:"reportedBy"`
	Error           string  `json:"error,omitempty"`
	Model           string  `json:"model,omitempty"`
	MCPStatus       string  `json:"mcpStatus,omitempty"`
	DurationSeconds int     `json:"durationSeconds"`
	CostUSD         float64 `json:"costUsd"`
	ToolCalls       int     `json:"toolCalls"`
	ServerCalls     int     `json:"serverCalls"`
	EntryCount      int     `json:"entryCount"`
	// Truncated 項目超過上限,有些被丟掉
	Truncated bool             `json:"truncated,omitempty"`
	Entries   []RunnerLogEntry `json:"entries,omitempty"`
	// LogsOff 那台電腦關閉了日誌上傳:這筆只有摘要(見 WithoutLogText)
	LogsOff bool `json:"logsOff,omitempty"`

	RunnerID     string     `json:"runnerId,omitempty"`
	RunnerName   string     `json:"runnerName,omitempty"`
	Owner        *ActorView `json:"owner,omitempty"`
	DetailHidden bool       `json:"detailHidden,omitempty"`
}

// WithoutLogText 日誌上傳關閉時的紀錄:只留摘要,沒有任何從執行輸出來的文字。
// 用允許清單組新的值(之後新增的欄位預設不帶);runner 送出前與 server 收到時用同一個
func (r RunnerRun) WithoutLogText() RunnerRun {
	return RunnerRun{
		RunID: r.RunID, TaskID: r.TaskID, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Outcome: r.Outcome, ReportedBy: r.ReportedBy,
		Model: r.Model, DurationSeconds: r.DurationSeconds, CostUSD: r.CostUSD, ToolCalls: r.ToolCalls, ServerCalls: r.ServerCalls,
		LogsOff: true,
	}
}

// 網頁能下給 runner 的指令。pause、stop 一律可以(擁有者或組織管理員);resume、start 會讓那台電腦開始執行,
// 只有擁有者能下,而且要那台電腦在本機打開「允許遠端啟動」(omixor-runner config remote on;預設關),runner 收到後自己再檢查一次
const (
	RunnerPause  = "pause"  // 不再自動領取新任務(進行中的照常做完)
	RunnerResume = "resume" // 解除暫停
	RunnerStop   = "stop"   // 停掉進行中的那筆(任務回報 blocked)
	RunnerStart  = "start"  // 啟動指定的待領取任務
)

// RunnerStartsWork 這個指令會讓 runner 開始執行
func RunnerStartsWork(action string) bool { return action == RunnerResume || action == RunnerStart }

// RunnerCommand 一則指令;TaskID:start 必填,stop 是要停的那一筆(不是它就不停)
type RunnerCommand struct {
	Action string `json:"action"`
	TaskID string `json:"taskId,omitempty"`
	// Digest start 專用:擁有者在網頁上看到的任務、相關內容與角色定義(StartDigest);runner 領取後比對
	Digest string `json:"digest,omitempty"`
}

// RunnerRecord server 記的一台 runner(一個組織一份)。Owner 是登入 runner 的人的 actor id,建立後不變
type RunnerRecord struct {
	Org           string
	ID            string
	Owner         string
	Name          string
	RemoteControl bool // 那台電腦最近一次回報的本機設定
	Paused        bool
	LogsOff       bool   // 那台電腦關閉了日誌上傳(只能在本機改)
	TaskID        string // 進行中的任務(空 = 閒置)
	// Held 最近一次回報的「等擁有者開始」任務
	Held     []RunnerHeldTask
	LastSeen Time
	// Command 還沒被 runner 取走的指令(Action 空 = 沒有)
	Command   RunnerCommand
	CommandAt Time
	// Settings 最近一次回報的角色設定;nil = 沒有回報(舊版 runner,或讀不到設定檔)
	Settings *[]RunnerAgentSetting
	// Changes 網頁下的設定修改(每個角色最多一筆:等待中,或最近的結果)
	Changes []RunnerSettingChange
}

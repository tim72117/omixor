package store

import (
	"errors"
	"time"

	"omixor-core/model"
)

// ErrRunnerOwner 這個 runner id 是別人的
var ErrRunnerOwner = errors.New("runner owned by another user")

// ErrRunnerBusy 上一個指令還沒被取走
var ErrRunnerBusy = errors.New("runner command pending")

// RunnerStore omixor-runner 回報的狀態、執行紀錄與待取的指令(表見 schema_runner.go)
type RunnerStore interface {
	// ListRunners 組織的 runner(最近回報的在前)
	ListRunners(org string) ([]model.RunnerRecord, error)
	GetRunner(org, id string) (*model.RunnerRecord, error)
	// SaveRunnerStatus 新增或更新狀態與回報的角色設定(不動指令與設定修改欄位)。id 已經是別人的回 ErrRunnerOwner
	SaveRunnerStatus(r model.RunnerRecord) error
	DeleteRunner(org, id string) error
	// UpdateRunnerChanges 鎖住那一列,把目前的紀錄交給 f,存下它回傳的設定修改清單(f 回錯誤就什麼都不改)
	UpdateRunnerChanges(org, id string, f func(model.RunnerRecord) ([]model.RunnerSettingChange, error)) error
	// SetRunnerCommand 放一則指令。已有還沒過期(at 在 expired 之後)的指令回 ErrRunnerBusy;
	// 例外:pause、stop 可以蓋掉待取的 resume、start(停下來優先)
	SetRunnerCommand(org, id string, cmd model.RunnerCommand, at, expired time.Time) error
	// TakeRunnerCommand 取走指令(讀出並清掉,同一則只拿得到一次);沒有或已過期回 nil
	TakeRunnerCommand(org, id string, expired time.Time) (*model.RunnerCommand, error)
	// SaveRunnerRun 新增或更新一筆執行紀錄,同一台只留最近 keep 筆
	SaveRunnerRun(org, runnerID string, run model.RunnerRun, keep int) error
	// ListRunnerRuns 組織最近 limit 筆(新的在前,不含日誌項目);taskID 非空只列那個任務的
	ListRunnerRuns(org, taskID string, limit int) ([]model.RunnerRun, error)
	GetRunnerRun(org, runnerID, runID string) (*model.RunnerRun, error)
}

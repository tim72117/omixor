// Package runner 是 omixor-runner 的核心:角色自動執行:派發(任務排進待領取)時,角色開了「自動執行」,就替它領取,
// 啟動這台機器上的 Claude Code(core/claude,claude -p,用登入 CLI 的訂閱額度)以角色身分處理,做完回報。
//
// 它是獨立軟體(runner/,不在 core、不在 server),由 cmd/omixor-runner 在使用者自己的電腦上明確啟動;
// server 與 console 都不啟動它(會啟動本機 claude、把角色憑證寫進暫存檔,不適合跑在雲端)。與外界的連線都經過 Host(internal/host 用 omixor server 的 REST 實作)。
//
//	設定:每個角色一份,存在宿主給的 Store(組織資料夾的 agent-runner.json;這台機器的設定,不進核心)
//	迴圈:Run 每 15 秒(任務有變動時提早)看目前組織的待領取任務;一次只跑一筆
//	領取:Host.Claim(用使用者 token 走 server 的 REST),拿到角色憑證
//	執行:角色憑證只寫進權限 600 的暫存 MCP 設定檔(--mcp-config),跑完刪掉;不放命令列、log、prompt 或回報
//	回報:Claude 自己回報了就不重複;仍是進行中時,成功回報 done(結果用最後的回覆),失敗回報 blocked
//
// 宿主實作 Host(取任務、領取、回報、存設定、通知畫面),測試與其他宿主可以各自提供。
package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"omixor-core/claude"
	"omixor-core/model"
	"omixor-core/service"
)

// Store 每個組織一組具名 JSON 文件(設定與執行日誌);文件不存在時 Read 要回 errors.Is(err, fs.ErrNotExist) 成立的錯誤
type Store interface {
	Read(org, name string, v any) error
	Write(org, name string, v any) error
}

// Host 宿主給自動執行的東西。方法會在任意 goroutine 呼叫,實作要自己處理鎖(呼叫端不拿任何宿主的鎖)
type Host interface {
	Store

	// CurrentOrg 迴圈要照看的組織(空白 = 沒有)
	CurrentOrg() string
	// FeatureEnabled 組織的系統設定有沒有開「自動執行」;關著就不領新任務
	FeatureEnabled(org string) bool

	// Agents 組織的全部角色;QueuedTasks 組織待領取的任務,附來源 Origin(迴圈只看這些;單筆查詢用 GetTask)
	Agents(org string) []model.Agent
	QueuedTasks(org string) []model.AgentTask
	// Claim 領取任務(in.TaskID 指定哪一筆)。by 是 StartTask 帶進來的人工啟動者(宿主自己定義的型別;迴圈領取是 nil,用系統身分)。
	// 被別人領走要回 service.Code(err) == 409 的錯誤
	Claim(org string, in service.ClaimInput, by any) (*service.ClaimResult, error)
	GetTask(org, id string) (*model.AgentTask, error)
	// Preview 開始前給擁有者看的任務、相關內容與角色定義(server 算的)
	Preview(org, id string) (*model.TaskPreview, error)
	// Release 放棄剛領到的任務(領到之後才發現不能執行),退回待領取
	Release(org, id, reason string) error
	// Report 系統身分回報(續約、補回報的退路);WorkerReport 以領取驗證碼代角色回報
	Report(org, id string, in service.TaskReport) (*model.AgentTask, error)
	WorkerReport(org, id, code string, in service.TaskReport) (*model.AgentTask, error)

	// AgentEndpoint 角色端點(/mcp/agent)的網址,寫進 MCP 設定檔
	AgentEndpoint() string
	// ProtectedDirs 工作資料夾不能包住的資料夾(宿主的資料與憑證所在)
	ProtectedDirs() []string

	// Changed 執行狀態變了(畫面該重讀);Subscribe 任務有變動時提早喚醒迴圈(回 nil 通道 = 只靠計時);
	// RoleFinished Claude 自己回報 done 或 blocked 時,宿主可在動態牆補一筆
	Changed()
	Subscribe() (<-chan struct{}, func())
	RoleFinished(g model.Agent, t model.AgentTask)
}

// Deps 可替換的外部依賴與時間參數(預設值見 New;測試與宿主可用 Tune 調整)。不要真的在測試裡呼叫 claude
type Deps struct {
	// Run 執行一次 Claude
	Run func(ctx context.Context, prompt string, o claude.Options, onEvent func(claude.Event)) (*claude.Result, error)
	// Find 找 claude 執行檔;找不到回 ""
	Find func() string
	// AuthStatus 執行 `claude auth status --json`(只查登入狀態,不呼叫模型、不碰憑證)
	AuthStatus func(ctx context.Context, bin string) ([]byte, error)
	// Logf 執行紀錄的 log(不能帶憑證)
	Logf func(format string, args ...any)
	// Now 時鐘
	Now func() time.Time
	// Interval 迴圈間隔;RenewEvery 執行中續約的間隔(核心的憑證 2 小時到期)
	Interval, RenewEvery time.Duration
}

func defaultDeps() Deps {
	return Deps{
		Run:  claude.Run,
		Find: LookClaudeBin,
		AuthStatus: func(ctx context.Context, bin string) ([]byte, error) {
			return exec.CommandContext(ctx, bin, "auth", "status", "--json").Output()
		},
		Logf: func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "角色自動執行:"+format+"\n", args...)
		},
		Now:        time.Now,
		Interval:   15 * time.Second,
		RenewEvery: 40 * time.Minute,
	}
}

// Runner 一個宿主一個:迴圈、目前這筆、執行紀錄與登入狀態都在這裡(沒有套件層級的狀態)
type Runner struct {
	host Host
	deps Deps
	st   state

	cfgMu sync.Mutex // 設定檔整份讀出、改一個角色、整份寫回:不同角色同時存時要序列化,否則後寫的會蓋掉先寫的
	logMu sync.Mutex // 執行日誌檔同理

	loopMu     sync.Mutex // Start、Shutdown 用
	loopCancel context.CancelFunc
	loopDone   chan struct{}
}

// New 建立。deps 的零值欄位用預設
func New(h Host, deps ...Deps) *Runner {
	d := defaultDeps()
	if len(deps) > 0 {
		o := deps[0]
		if o.Run != nil {
			d.Run = o.Run
		}
		if o.Find != nil {
			d.Find = o.Find
		}
		if o.AuthStatus != nil {
			d.AuthStatus = o.AuthStatus
		}
		if o.Logf != nil {
			d.Logf = o.Logf
		}
		if o.Now != nil {
			d.Now = o.Now
		}
		if o.Interval > 0 {
			d.Interval = o.Interval
		}
		if o.RenewEvery > 0 {
			d.RenewEvery = o.RenewEvery
		}
	}
	return &Runner{host: h, deps: d, st: state{skip: map[string]time.Time{}, wake: make(chan struct{}, 1)}}
}

// Tune 調整依賴(測試與宿主用;要在啟動前呼叫)
func (r *Runner) Tune(f func(*Deps)) { f(&r.deps) }

// UserError 給使用者看的錯誤(宿主的畫面直接顯示訊息)
type UserError struct{ Message string }

func (e UserError) Error() string { return e.Message }

// Package store 是 omixor-voice-agent 在本機存的資料,全部在代理自己的資料夾,不存進 server:
//
//	<資料夾>/settings.json   server、組織、代理名稱、旁白專案路徑、npm 指令、逾時、重收間隔
//	<資料夾>/state.json      正在跑的代理的狀態(pid、目前這筆),給 status、stop 與「同一台只跑一個」用;不含憑證
//	<資料夾>/jobs.log        最近 50 筆做完的工作(JSON 陣列,日誌已遮蔽機密並截短)
//
// 資料夾預設是使用者設定資料夾下的 omixor-voice-agent(macOS ~/Library/Application Support、Linux $XDG_CONFIG_HOME 或 ~/.config),
// 環境變數 OMIXOR_VOICE_AGENT_DIR 可覆寫。資料夾權限 0700、檔案 0600(設定裡有專案路徑,日誌有工作內容);寫入是原子的(暫存檔再改名)。
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"omixor-core/fsutil"

	"omixor-voice-agent/internal/pipeline"
)

// JobsKept jobs.log 保留幾筆
const JobsKept = 50

// Dir 資料夾
type Dir struct{ Root string }

// DefaultRoot OMIXOR_VOICE_AGENT_DIR > 使用者設定資料夾/omixor-voice-agent
func DefaultRoot() (string, error) {
	if d := os.Getenv("OMIXOR_VOICE_AGENT_DIR"); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("找不到使用者設定資料夾,請設定 OMIXOR_VOICE_AGENT_DIR:%v", err)
	}
	return filepath.Join(base, "omixor-voice-agent"), nil
}

// Open 開啟預設資料夾
func Open() (Dir, error) {
	r, err := DefaultRoot()
	return Dir{Root: r}, err
}

// Path 資料夾內的檔案路徑
func (d Dir) Path(name string) string { return filepath.Join(d.Root, name) }

// ReadJSON 讀並解析;不存在回 fs.ErrNotExist
func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// WriteJSON 原子寫入(0600,上層資料夾 0700)
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(b, '\n'), fsutil.Opts{})
}

// Settings 代理的設定
type Settings struct {
	Server      string `json:"server,omitempty"` // 空白 = 用登入的那台
	Org         string `json:"org,omitempty"`
	AgentName   string `json:"agentName,omitempty"`
	ShuttlePath string `json:"shuttlePath,omitempty"`
	NPMCommand  string `json:"npmCommand,omitempty"` // 空白 = npm
	Bucket      string `json:"bucket,omitempty"`     // 選填:GCS bucket(輸出沒有音檔網址時用來組網址)
	// 逾時(分鐘),0 = 預設(送出批次 30、收結果 10)
	BatchTimeoutMinutes   int `json:"batchTimeoutMinutes,omitempty"`
	CollectTimeoutMinutes int `json:"collectTimeoutMinutes,omitempty"`
	// 還沒生成好時的重收間隔與總等待上限(秒),0 = 預設(5 分鐘、12 小時)
	CollectRetrySeconds   int `json:"collectRetrySeconds,omitempty"`
	CollectMaxWaitSeconds int `json:"collectMaxWaitSeconds,omitempty"`
}

// LoadSettings 沒有檔案是空的
func (d Dir) LoadSettings() (Settings, error) {
	var s Settings
	if err := ReadJSON(d.Path("settings.json"), &s); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Settings{}, err
	}
	return s, nil
}

// SaveSettings 存設定
func (d Dir) SaveSettings(s Settings) error { return WriteJSON(d.Path("settings.json"), s) }

// PipelineConfig 轉成執行工作用的設定
func (s Settings) PipelineConfig(protected []string) pipeline.Config {
	retry := time.Duration(s.CollectRetrySeconds) * time.Second
	if retry > 0 {
		retry = max(retry, pipeline.MinCollectRetry) // 手改設定檔也守住下限
	}
	return pipeline.Config{Shuttle: s.ShuttlePath, NPM: s.NPMCommand, Bucket: s.Bucket, Protected: protected,
		BatchTimeout:   time.Duration(s.BatchTimeoutMinutes) * time.Minute,
		CollectTimeout: time.Duration(s.CollectTimeoutMinutes) * time.Minute,
		CollectRetry:   retry,
		CollectMaxWait: time.Duration(s.CollectMaxWaitSeconds) * time.Second}
}

// LoadJobs 最近的工作(新的在前);沒有檔案是空的
func (d Dir) LoadJobs() []pipeline.Record {
	var l []pipeline.Record
	_ = ReadJSON(d.Path("jobs.log"), &l)
	return l
}

// AppendJob 加一筆到最前面,只留 JobsKept 筆
func (d Dir) AppendJob(r pipeline.Record) error {
	l := append([]pipeline.Record{r}, d.LoadJobs()...)
	if len(l) > JobsKept {
		l = l[:JobsKept]
	}
	return WriteJSON(d.Path("jobs.log"), l)
}

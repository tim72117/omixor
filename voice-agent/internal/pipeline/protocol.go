// Package pipeline 是 omixor-voice-agent 的核心:領工作的迴圈(含租約心跳)、在本機執行 npm run voice 的流程、
// 前後比對 .voice.json、取出音檔網址。只依賴 Host 介面(server 的兩條路由)與 Cmd 介面(外部程式),測試換成假的。
//
// 代理協定(所有路由在 /api/orgs/{org}/integrations/voice/ 底下,用使用者的 omx_ token):
//
//	POST agent/next              {"agent":"名稱","caps":["batch","collect"]} → {"job":null} 或 {"job":{id,kind,script,options,lease}}
//	POST agent/jobs/{id}/report  {"state":"running|done|failed","message":"…","result":{files,audio,log}}
//
// 工作領到後有 lease 秒的租約,代理要定期送 running(每 lease/3 秒,最長 MaxHeartbeat);回 409 表示租約丟了或工作被取消,要立刻停掉工作。
package pipeline

import (
	"encoding/json"
	"errors"
	"time"
)

const (
	KindBatch   = "batch"   // npm run voice -- <腳本> --batch:送出批次
	KindCollect = "collect" // npm run voice -- --collect:收結果

	StateRunning = "running"
	StateDone    = "done"
	StateFailed  = "failed"
)

// 協定上限(超過的 server 會拒絕,代理先自己擋下並回報失敗)
const (
	MaxBodyBytes    = 2 << 20   // 一次回報的 JSON 總大小
	MaxFiles        = 20        // result.files 最多幾個
	MaxFileBytes    = 256 << 10 // 每個檔案的 after 上限
	MaxLogBytes     = 64 << 10  // result.log 上限(超過保留尾端)
	MaxMessageRunes = 500       // message 上限
	MaxAudio        = 500       // result.audio 最多幾筆(代理自己的上限,避免異常輸出灌爆回報)
	MaxAgentName    = 60
)

// Job server 派給代理的一個工作
type Job struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Script string `json:"script"` // shuttle 專案內的相對路徑,*.voice.json
	// Options 原樣收下(RawMessage),由 Executor 寬鬆解析;格式錯誤只讓這個工作失敗,不會讓整個領取失敗
	Options json.RawMessage `json:"options,omitempty"`
	Lease   int             `json:"lease"` // 租約秒數
}

// File 一個有變動的檔案(路徑相對於 shuttle 專案根目錄)
type File struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	After  string `json:"after"`
	SHA256 string `json:"sha256"` // after 的 sha256(十六進位)
}

// Audio 一段新音檔(只收 https://storage.googleapis.com/ 的網址)
type Audio struct {
	Segment string  `json:"segment"`
	URL     string  `json:"url"`
	Seconds float64 `json:"seconds"`
}

// Result done 回報的內容
type Result struct {
	Files []File  `json:"files"`
	Audio []Audio `json:"audio"`
	Log   string  `json:"log"`
}

// Report 一次回報
type Report struct {
	Agent   string  `json:"agent"` // 代理名稱;每次回報都帶,雲端會比對領工作時的名稱(不符回 409)
	State   string  `json:"state"`
	Message string  `json:"message"`
	Result  *Result `json:"result,omitempty"`
}

// Host 代理看到的 server:兩條路由
type Host interface {
	// Next 領一個工作;沒有工作回 (nil, nil)
	Next(agent string, caps []string) (*Job, error)
	// Report 回報;租約已丟(HTTP 409)回 ErrLeaseLost
	Report(id string, r Report) error
}

// ErrLeaseLost server 回 409:租約已丟(逾時被收回或工作被取消),代理要停掉這個工作且不再回報
var ErrLeaseLost = errors.New("租約已丟失(HTTP 409)")

// Current 目前正在做的工作(給 status 用)
type Current struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Script    string    `json:"script"`
	StartedAt time.Time `json:"startedAt"`
}

// Record 一筆做完的工作(jobs.log 的一列;Log 已遮蔽機密並截短)
type Record struct {
	ID              string    `json:"id"`
	Kind            string    `json:"kind"`
	Script          string    `json:"script"`
	Outcome         string    `json:"outcome"` // done、failed、lease-lost、stopped、unreported
	Message         string    `json:"message"`
	StartedAt       time.Time `json:"startedAt"`
	DurationSeconds int       `json:"durationSeconds"`
	Files           int       `json:"files"`
	Audio           int       `json:"audio"`
	Log             string    `json:"log,omitempty"`
}

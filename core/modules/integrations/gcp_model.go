package integrations

import (
	"math"
	"strings"
	"time"

	"omixor-core/model"
)

// GCP 唯讀整合的資料型別與純計算(從 console 的 gcp.go 搬來;解析在 gcp_parse.go)。
// 只讀:不會部署、改流量、執行 Job。回傳的欄位名稱與 console 的畫面資料一致(狀態用代碼,顯示文字由畫面決定)。

// GCPSeverities 日誌嚴重程度(由低到高)
var GCPSeverities = []string{"DEFAULT", "INFO", "WARNING", "ERROR", "CRITICAL"}

// gcpDocKind 存放組織 GCP 設定的 OrgDoc kind
const gcpDocKind = "gcp"

// GCPDefaultRegion 沒設定區域時的預設
const GCPDefaultRegion = "asia-east1"

// GCPSettings 組織的 GCP 設定(只有非機密設定;憑證在 P1 的加密憑證)
type GCPSettings struct {
	Project string `json:"project"`
	Region  string `json:"region"`
	// Services、Jobs 追蹤哪些 Cloud Run 服務與 Job;空 = 該專案區域內全部
	Services []string `json:"services"`
	Jobs     []string `json:"jobs"`
	// Saved 核心存過這份設定(false = 回傳的是空白預設)
	Saved          bool             `json:"saved"`
	UpdatedAt      *model.Time      `json:"updatedAt,omitempty"`
	UpdatedBy      string           `json:"updatedBy,omitempty"`
	UpdatedByActor *model.ActorView `json:"updatedByActor,omitempty"`
}

// DefaultGCPSettings 沒存過時的空白預設
func DefaultGCPSettings() GCPSettings {
	return GCPSettings{Region: GCPDefaultRegion, Services: []string{}, Jobs: []string{}}
}

// Configured 有專案與區域才能讀
func (s GCPSettings) Configured() bool { return s.Project != "" && s.Region != "" }

// GCPSettingsInput 修改設定:欄位是 nil 就不動(Services、Jobs 給了就整份取代)
type GCPSettingsInput struct {
	Project  *string   `json:"project,omitempty"`
	Region   *string   `json:"region,omitempty"`
	Services *[]string `json:"services,omitempty"`
	Jobs     *[]string `json:"jobs,omitempty"`
}

// GCPSettingsView GET/POST settings 的回應:設定 + 目前用哪種憑證 + (ADC 時)伺服器允許選的專案
type GCPSettingsView struct {
	GCPSettings
	// Auth "adc"(伺服器的 Cloud Run 執行身分)、"service_account"(組織自己的金鑰)、"oauth"、"none"(沒有組織憑證,伺服器也沒開放執行身分給這個組織)或 "unavailable"
	Auth string `json:"auth"`
	// AllowedProjects ADC 時這個組織可以選的專案(伺服器設定);用組織金鑰時不受限,是 nil
	AllowedProjects []string `json:"allowedProjects,omitempty"`
}

type GCPTraffic struct {
	Percent  int    `json:"percent"`
	Revision string `json:"revision"`
	Tag      string `json:"tag"`
}

type GCPService struct {
	ID             string       `json:"id"`
	Image          string       `json:"image"`
	ImageTag       string       `json:"imageTag"`
	LastModifier   string       `json:"lastModifier"`
	LatestCreated  string       `json:"latestCreated"`
	LatestReady    string       `json:"latestReady"`
	MaxInstances   int          `json:"maxInstances"`
	Message        string       `json:"message"`
	Ready          bool         `json:"ready"`
	RolloutPending bool         `json:"rolloutPending"`
	State          string       `json:"state"`
	Traffic        []GCPTraffic `json:"traffic"`
	UpdatedAt      *model.Time  `json:"updatedAt,omitempty"`
	URL            string       `json:"url"`
}

// rolloutPending 最新建立的版本還沒好(部署中或失敗)
func (s GCPService) rolloutPending() bool {
	return s.LatestCreated != "" && s.LatestCreated != s.LatestReady
}

type GCPRevision struct {
	CreatedAt *model.Time `json:"createdAt,omitempty"`
	ID        string      `json:"id"`
	Image     string      `json:"image"`
	ImageTag  string      `json:"imageTag"`
	Message   string      `json:"message"`
	Ready     bool        `json:"ready"`
}

type GCPExecution struct {
	Cancelled       int         `json:"cancelled"`
	CompletedAt     *model.Time `json:"completedAt,omitempty"`
	CreatedAt       *model.Time `json:"createdAt,omitempty"`
	Failed          int         `json:"failed"`
	ID              string      `json:"id"`
	Message         string      `json:"message"`
	Running         int         `json:"running"`
	StartedAt       *model.Time `json:"startedAt,omitempty"`
	Succeeded       int         `json:"succeeded"`
	Tasks           int         `json:"tasks"`
	Status          string      `json:"status"` // running、pending、cancelled、failed、succeeded
	DurationSeconds *int        `json:"durationSeconds,omitempty"`
}

// status 狀態代碼
func (e GCPExecution) status() string {
	if e.CompletedAt == nil {
		if e.Running > 0 || e.StartedAt != nil {
			return "running"
		}
		return "pending"
	}
	if e.Cancelled > 0 && e.Failed == 0 && e.Succeeded < e.Tasks {
		return "cancelled"
	}
	if e.Failed > 0 || e.Succeeded < e.Tasks {
		return "failed"
	}
	return "succeeded"
}

// duration 開始(沒有就用建立時間)到完成的秒數;還沒完成回 false
func (e GCPExecution) duration() (int, bool) {
	s := e.StartedAt
	if s == nil {
		s = e.CreatedAt
	}
	if s == nil || e.CompletedAt == nil {
		return 0, false
	}
	return int(e.CompletedAt.Sub(s.Time).Seconds()), true
}

// finish 補上由其他欄位算出來的狀態與時間長度
func (e GCPExecution) finish() GCPExecution {
	e.Status = e.status()
	if d, ok := e.duration(); ok {
		e.DurationSeconds = &d
	}
	return e
}

type GCPJob struct {
	ID         string         `json:"id"`
	Latest     *GCPExecution  `json:"latest,omitempty"`
	Executions []GCPExecution `json:"executions"`
}

type GCPLogEntry struct {
	HTTPStatus *int        `json:"httpStatus,omitempty"`
	ID         string      `json:"id"`
	Latency    string      `json:"latency"`
	Method     string      `json:"method"`
	RequestURL string      `json:"requestUrl"`
	Resource   string      `json:"resource"`
	Revision   string      `json:"revision"`
	Severity   string      `json:"severity"`
	Text       string      `json:"text"`
	Timestamp  *model.Time `json:"timestamp,omitempty"`
}

type GCPPoint struct {
	Series string     `json:"series"`
	Time   model.Time `json:"time"`
	Value  float64    `json:"value"`
}

type GCPMetrics struct {
	Hours      int        `json:"hours"`
	Instances  []GCPPoint `json:"instances"`
	LatencyP95 []GCPPoint `json:"latencyP95"`
	Requests   []GCPPoint `json:"requests"`
}

// total 某一類(2xx、4xx、5xx)的請求數
func (m GCPMetrics) total(cls string) int {
	sum := 0.0
	for _, p := range m.Requests {
		if cls == "" || p.Series == cls {
			sum += p.Value
		}
	}
	return int(sum)
}

func (m GCPMetrics) errorRate() float64 {
	if t := m.total(""); t > 0 {
		return float64(m.total("5xx")) / float64(t)
	}
	return 0
}

func gcpMax(ps []GCPPoint) float64 {
	mx := 0.0
	for i, p := range ps {
		if i == 0 || p.Value > mx {
			mx = p.Value
		}
	}
	return mx
}

// GCPMetricsTotals 同 console MCP 的 totals
type GCPMetricsTotals struct {
	Requests     int     `json:"requests"`
	Req2xx       int     `json:"2xx"`
	Req4xx       int     `json:"4xx"`
	Req5xx       int     `json:"5xx"`
	ErrorRate5xx float64 `json:"errorRate5xx"`
	MaxP95ms     float64 `json:"maxP95ms"`
	MaxInstances int     `json:"maxInstances"`
}

// GCPMetricsResult GET metrics 的回應:時間序列 + 總計
type GCPMetricsResult struct {
	GCPMetrics
	Totals GCPMetricsTotals `json:"totals"`
}

func newGCPMetricsResult(m GCPMetrics) GCPMetricsResult {
	return GCPMetricsResult{GCPMetrics: m, Totals: GCPMetricsTotals{
		Requests: m.total(""), Req2xx: m.total("2xx"), Req4xx: m.total("4xx"), Req5xx: m.total("5xx"),
		ErrorRate5xx: math.Round(m.errorRate()*10000) / 10000, MaxP95ms: math.Round(gcpMax(m.LatencyP95)),
		MaxInstances: int(gcpMax(m.Instances)),
	}}
}

// GCPSnapshot 概況:服務與 Job 的目前狀態
type GCPSnapshot struct {
	Services []GCPService `json:"services"`
	Jobs     []GCPJob     `json:"jobs"`
}

// GCPOverview GET overview 的回應。RateLimited = 上游限流,內容是舊的(stale)
type GCPOverview struct {
	GCPSnapshot
	Project     string     `json:"project"`
	Region      string     `json:"region"`
	FetchedAt   model.Time `json:"fetchedAt"`
	Stale       bool       `json:"stale"`
	RateLimited bool       `json:"rateLimited"`
	ConsoleURL  string     `json:"consoleUrl"`
}

// gcpConsoleURL Cloud Run 主控台網址;專案、區域已驗證過格式(只有小寫字母、數字、連字號)
func gcpConsoleURL(project, region, service, job string) string {
	switch {
	case service != "":
		return "https://console.cloud.google.com/run/detail/" + region + "/" + service + "/metrics?project=" + project
	case job != "":
		return "https://console.cloud.google.com/run/jobs/details/" + region + "/" + job + "/executions?project=" + project
	}
	return "https://console.cloud.google.com/run?project=" + project
}

// gcpLastPart 資源名稱最後一段(projects/p/locations/r/services/s → s)
func gcpLastPart(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '/' })
	if len(parts) == 0 {
		return s
	}
	return parts[len(parts)-1]
}

// gcpImageTag 映像只顯示 tag 或 digest 的前幾碼
func gcpImageTag(image string) string {
	if i := strings.Index(image, "@"); i >= 0 {
		return gcpPrefixRunes(image[i+1:], 19)
	}
	if i := strings.LastIndex(image, ":"); i >= 0 && !strings.Contains(image[i:], "/") {
		return gcpPrefixRunes(image[i+1:], 12)
	}
	return gcpLastPart(image)
}

func gcpPrefixRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func gcpContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// gcpTimeOrPast 排序用:nil 當作最早
func gcpTimeOrPast(t *model.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.Time
}

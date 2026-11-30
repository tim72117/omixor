package voice

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"omixor-core/model"
	"omixor-core/service"
)

// 工作的資料格式與輸入檢查。

// 工作狀態:queued → running → review → published;cancelled(排隊中、執行中、待審核都可以)、failed(執行失敗或代理回報失敗)。
// published 只能由發佈路由從 review 轉過去(發佈只有瀏覽器的人能按,見 publish.go);
// failed 可以重試回到 queued
const (
	stateQueued    = "queued"
	stateRunning   = "running"
	stateReview    = "review"
	statePublished = "published"
	stateCancelled = "cancelled"
	stateFailed    = "failed"
)

var allStates = []string{stateQueued, stateRunning, stateReview, statePublished, stateCancelled, stateFailed}

// finishedStates 已經結束的狀態(可以從清單移除)
var finishedStates = []string{statePublished, stateCancelled, stateFailed}

func validState(s string) bool {
	for _, x := range allStates {
		if x == s {
			return true
		}
	}
	return false
}

// 工作種類(代理的 caps 用同樣的名稱):batch = 送出批次(npm run voice -- <腳本> --batch);collect = 收結果(npm run voice -- --collect)
const (
	kindBatch   = "batch"
	kindCollect = "collect"
)

var allKinds = []string{kindBatch, kindCollect}

func validKind(k string) bool { return k == kindBatch || k == kindCollect }

// 大小與數量上限(代理協定的一部分,代理端有同樣的常數)
const (
	maxScriptLen    = 300
	maxOptionsBytes = 8 << 10
	maxMessageRunes = 500
	maxAgentName    = 60
	maxCaps         = 8
	maxBodyBytes    = 2 << 20   // 一次回報的 JSON 總大小
	maxFiles        = 20        // result.files 最多幾個
	maxFileBytes    = 256 << 10 // 每個檔案的 after(與 before)上限
	maxLogBytes     = 64 << 10  // result.log 上限
	maxAudio        = 1000      // result.audio 最多幾筆
	maxQueued       = 50        // 每個組織排隊中的工作上限
	maxRunning      = 1         // 每個組織同時執行的工作上限
	maxInputBytes   = 32 << 10  // 瀏覽器 / REST 送工作、設定的 body 上限
	leaseSeconds    = 600       // 領到工作的租約(代理每 lease/3 秒、最長 20 秒送一次 running)
	maxListed       = 100
)

// audioHost 試聽音檔只收這個主機(畫面直接從這裡播放;CSP 的 media-src 也只開放它)
const audioHost = "storage.googleapis.com"

var scriptRe = regexp.MustCompile(`^[A-Za-z0-9_./-]+\.voice\.json$`)

// validPath 旁白清單路徑(script 與 result.files[].path 共用):pattern、長度、沒有 . / .. / 空白的段、不是絕對路徑
func validPath(p string) bool {
	if len(p) > maxScriptLen || !scriptRe.MatchString(p) || strings.HasPrefix(p, "/") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// checkScript 送出與重試共用:script 要是合法路徑;只有收結果(collect)與 options.all 的批次可以不給(同代理的規則,voice-agent pipeline/run.go)
func checkScript(kind, script string, options json.RawMessage) error {
	var o struct {
		All bool `json:"all"`
	}
	optional := kind == kindCollect || (json.Unmarshal(options, &o) == nil && o.All)
	if (script == "" && optional) || validPath(script) {
		return nil
	}
	return errBadScript()
}

func errBadScript() error {
	return service.Fail(400, "script must be a repo-relative path ending in .voice.json, made of letters, digits, _ . - and / only, with no .. segments (at most %d characters)", maxScriptLen)
}

// cleanOptions options 要是 JSON 物件(沒給 = {}),壓縮後不超過上限
func cleanOptions(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return json.RawMessage(`{}`), nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, service.Fail(400, "options must be a JSON object")
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil || buf.Len() > maxOptionsBytes {
		return nil, service.Fail(400, "options must be at most %d bytes of JSON", maxOptionsBytes)
	}
	return json.RawMessage(buf.Bytes()), nil
}

// cleanText 去控制字元(保留換行)與頭尾空白,限字數
func cleanText(s string, max int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' {
			return -1
		}
		return r
	}, s))
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// cleanAgentName 代理名稱:去控制字元、不能空、最多 maxAgentName 字
func cleanAgentName(s string) (string, error) {
	n := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	if n == "" || utf8.RuneCountInString(n) > maxAgentName {
		return "", service.Fail(400, "agent must be a name of 1 to %d characters", maxAgentName)
	}
	return n, nil
}

// newID 工作 id(UUID v4)
func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	h := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func validID(id string) bool { return uuidRe.MatchString(id) }

// File 代理回報的一份有變動的檔案(路徑相對於旁白專案根目錄)。Publish 是伺服器發佈時寫的(代理送的會被清掉)
type File struct {
	Path   string `json:"path"`
	Before string `json:"before,omitempty"`
	After  string `json:"after"`
	SHA256 string `json:"sha256"`
	// Course、Lesson 選填:網站用來把腳本對應到哪一課(發佈時放進 PUT 的 query);沒給就不帶
	Course  string `json:"course,omitempty"`
	Lesson  string `json:"lesson,omitempty"`
	Publish string `json:"publish,omitempty"` // "" 還沒發佈、"ok"、或失敗的句子
}

// Audio 一段新音檔:畫面直接播放 url
type Audio struct {
	Segment string  `json:"segment"`
	URL     string  `json:"url"`
	Seconds float64 `json:"seconds"`
}

// Result 代理 done 回報的內容
type Result struct {
	Files []File  `json:"files"`
	Audio []Audio `json:"audio"`
	Log   string  `json:"log,omitempty"`
}

// validAudioURL 只收 https://storage.googleapis.com/<bucket>/<物件>(沒有帳密、query、fragment)
func validAudioURL(raw string) bool {
	if len(raw) > 1000 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() != audioHost || u.Port() != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return strings.Count(strings.TrimPrefix(u.Path, "/"), "/") >= 1 && !strings.Contains(u.Path, "..")
}

// validate 檢查並整理代理的 done 結果(上限、路徑、checksum、URL);回傳可存的版本
func (r *Result) validate() error {
	if r == nil {
		return service.Fail(400, "result is required when state is done")
	}
	if len(r.Files) > maxFiles {
		return service.Fail(413, "result.files has %d entries; at most %d are accepted", len(r.Files), maxFiles)
	}
	if len(r.Audio) > maxAudio {
		return service.Fail(413, "result.audio has %d entries; at most %d are accepted", len(r.Audio), maxAudio)
	}
	if len(r.Log) > maxLogBytes {
		return service.Fail(413, "result.log is larger than %d bytes", maxLogBytes)
	}
	seen := map[string]bool{}
	for i := range r.Files {
		f := &r.Files[i]
		f.Publish = "" // 發佈結果只有伺服器能寫
		switch {
		case !validPath(f.Path):
			return service.Fail(400, "result.files[%d].path is not a valid .voice.json path", i)
		case seen[f.Path]:
			return service.Fail(400, "result.files[%d].path is listed twice", i)
		case len(f.After) > maxFileBytes || len(f.Before) > maxFileBytes:
			return service.Fail(413, "result.files[%d] is larger than %d bytes", i, maxFileBytes)
		case !json.Valid([]byte(f.After)):
			return service.Fail(400, "result.files[%d].after is not valid JSON", i)
		case sha256Hex(f.After) != strings.ToLower(f.SHA256):
			return service.Fail(400, "result.files[%d].sha256 does not match the sha256 of after", i)
		case len(f.Course) > 100 || len(f.Lesson) > 100:
			return service.Fail(400, "result.files[%d].course and lesson are at most 100 characters", i)
		}
		f.SHA256 = strings.ToLower(f.SHA256)
		f.Course, f.Lesson = cleanText(f.Course, 100), cleanText(f.Lesson, 100)
		seen[f.Path] = true
	}
	for i := range r.Audio {
		a := &r.Audio[i]
		switch {
		case !validAudioURL(a.URL):
			return service.Fail(400, "result.audio[%d].url must be an https://%s/ object URL", i, audioHost)
		case utf8.RuneCountInString(a.Segment) > 200:
			return service.Fail(400, "result.audio[%d].segment is too long", i)
		case math.IsNaN(a.Seconds) || math.IsInf(a.Seconds, 0) || a.Seconds < 0 || a.Seconds > 36000:
			return service.Fail(400, "result.audio[%d].seconds is out of range", i)
		}
		a.Segment = cleanText(a.Segment, 200)
	}
	if r.Files == nil {
		r.Files = []File{}
	}
	if r.Audio == nil {
		r.Audio = []Audio{}
	}
	return nil
}

// Job 資料庫裡的一個工作
type Job struct {
	ID          string
	Org         string
	Kind        string
	State       string
	Script      string
	Options     json.RawMessage
	RequestedBy string // actor id
	Agent       string
	LeasedBy    string // 領工作的使用者(actor id);只有他能回報
	LeaseUntil  *model.Time
	Message     string
	Result      *Result
	CreatedAt   model.Time
	UpdatedAt   model.Time
	PublishedAt *model.Time
	PublishedBy string
}

// FileSummary 清單與詳情裡的檔案摘要:沒有 after 的內容,只有路徑、checksum、大小
type FileSummary struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Size    int    `json:"size"`
	Publish string `json:"publish,omitempty"`
}

// JobInfo 工作的共同欄位(給畫面與 MCP 看;不含檔案內容與機密)
type JobInfo struct {
	ID               string           `json:"id"`
	Kind             string           `json:"kind"`
	State            string           `json:"state"`
	Script           string           `json:"script"`
	Options          json.RawMessage  `json:"options"`
	RequestedBy      string           `json:"requestedBy,omitempty"`
	RequestedByActor *model.ActorView `json:"requestedByActor,omitempty"`
	Agent            string           `json:"agent,omitempty"`
	LeaseUntil       *model.Time      `json:"leaseUntil,omitempty"`
	Message          string           `json:"message,omitempty"`
	CreatedAt        model.Time       `json:"createdAt"`
	UpdatedAt        model.Time       `json:"updatedAt"`
	PublishedAt      *model.Time      `json:"publishedAt,omitempty"`
	PublishedBy      string           `json:"publishedBy,omitempty"`
	PublishedByActor *model.ActorView `json:"publishedByActor,omitempty"`
	AudioCount       int              `json:"audioCount"`
}

// JobView 清單裡的工作:檔案只有摘要(沒有內容)
type JobView struct {
	JobInfo
	Files []FileSummary `json:"files"`
}

// DetailFile 詳情裡的檔案:摘要加上 unified diff(有上限)
type DetailFile struct {
	FileSummary
	Course        string `json:"course,omitempty"`
	Lesson        string `json:"lesson,omitempty"`
	IsNew         bool   `json:"isNew"`
	Diff          string `json:"diff"`
	DiffTruncated bool   `json:"diffTruncated,omitempty"`
}

// JobDetail 一個工作的詳情:檔案帶 diff、音檔清單與代理的紀錄
type JobDetail struct {
	JobInfo
	Files []DetailFile `json:"files"`
	Audio []Audio      `json:"audio"`
	Log   string       `json:"log,omitempty"`
}

func sha256Hex(s string) string { return sha256HexBytes([]byte(s)) }

func sha256HexBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

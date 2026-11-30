package consoleimport

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"omixor-core/model"
	"omixor-core/moduledb"
	"omixor-core/service"
)

// Run 一次匯入的執行環境,交給各模組的 ImportConsole 用
type Run struct {
	Ctx context.Context
	Svc *service.Service
	// DB 目標資料庫(模組寫自己的表用)
	DB moduledb.DB
	// P 執行匯入的人;每個寫入仍照核心與模組的授權檢查
	P    *model.Principal
	Data *Data
	// DryRun 只回報會做什麼:不可以寫任何資料(包括解析署名,那會建立 actor)
	DryRun bool
	// Orgs 這次要匯入的組織:資料裡有、server 上存在、P 是管理員(排序)
	Orgs []string
	// VoiceOrg 舊 console 整台共用的旁白資料要放到哪個組織;空 = 沒指定
	VoiceOrg string
	Report   *Report

	claimed map[string]bool
	actors  map[string]func(string) (string, error)
}

// Add 記一筆報告
func (r *Run) Add(s Status, org, source, format string, args ...any) {
	r.Report.Entries = append(r.Report.Entries, Entry{Status: s, Org: org, Source: source, Detail: fmt.Sprintf(format, args...)})
}

// Imported 寫進去了(試跑:會寫)
func (r *Run) Imported(org, source, format string, args ...any) {
	r.Add(Imported, org, source, format, args...)
}

// Skipped 沒匯入與原因
func (r *Run) Skipped(org, source, format string, args ...any) {
	r.Add(Skipped, org, source, format, args...)
}

// Manual 要人另外處理
func (r *Run) Manual(org, source, format string, args ...any) {
	r.Add(Manual, org, source, format, args...)
}

// Rejected 寫入失敗的分流:資料或權限的問題(4xx)記成略過、回 nil 讓匯入繼續;其他錯誤原樣回傳,整個匯入中止
func (r *Run) Rejected(org, source string, err error) error {
	if code := service.Code(err); code >= 400 && code < 500 {
		r.Skipped(org, source, "rejected by the server: %v", err)
		return nil
	}
	return fmt.Errorf("%s: %w", source, err)
}

// Claim 這份文件有人處理了(最後沒人認領的文件另外回報)
func (r *Run) Claim(path string) {
	if r.claimed == nil {
		r.claimed = map[string]bool{}
	}
	r.claimed[path] = true
}

// Claimed 這份文件有沒有人處理過
func (r *Run) Claimed(path string) bool { return r.claimed[path] }

// Doc 讀一份文件解到 v,並認領它。沒有回 false;格式不對記一筆略過、回 false
func (r *Run) Doc(org, path string, v any) bool {
	b, ok := r.Data.Docs[path]
	if !ok {
		return false
	}
	r.Claim(path)
	if err := json.Unmarshal(b, v); err != nil {
		r.Skipped(org, path, "not the expected JSON format")
		return false
	}
	return true
}

// OrgFile 組織文件的路徑
func OrgFile(org, name string) string { return "orgs/" + org + "/" + name }

// EachOrgDoc 對每個要匯入、且有 name 這份文件的組織呼叫 fn
func EachOrgDoc[T any](r *Run, name string, fn func(org, source string, doc T) error) error {
	for _, org := range r.Orgs {
		var doc T
		source := OrgFile(org, name)
		if !r.Doc(org, source, &doc) {
			continue
		}
		if err := fn(org, source, doc); err != nil {
			return err
		}
	}
	return nil
}

// Actor 舊資料裡的「誰」字串 → actor id(規則同其他匯入)。試跑時不要呼叫
func (r *Run) Actor(org, raw string) (string, error) {
	f := r.actors[org]
	if f == nil {
		var err error
		if f, err = r.Svc.ImportActors(r.P, org); err != nil {
			return "", err
		}
		if r.actors == nil {
			r.actors = map[string]func(string) (string, error){}
		}
		r.actors[org] = f
	}
	return f(raw)
}

// Connection 舊 console 的一條連線(只取匯入要的欄位;權杖不在檔案裡,也不搬)
type Connection struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	BaseURL      string `json:"baseURL"`
	IsProduction bool   `json:"isProduction"`
}

// ConnectionsFile 舊的各組織連線清單
const ConnectionsFile = "connections.json"

// Connection 找組織的一條舊連線
func (r *Run) Connection(org, id string) (Connection, bool) {
	var list []Connection
	if err := json.Unmarshal(r.Data.Docs[OrgFile(org, ConnectionsFile)], &list); err != nil {
		return Connection{}, false
	}
	for _, c := range list {
		if c.ID == id && id != "" {
			return c, true
		}
	}
	return Connection{}, false
}

// StableID 由舊資料的識別欄位算出固定的 UUID 形式 id:重跑匯入認得出已經匯入過的
func StableID(parts ...string) string {
	sum := sha256.Sum256([]byte("omixor-console\x00" + strings.Join(parts, "\x00")))
	b := sum[:16]
	b[6], b[8] = b[6]&0x0f|0x80, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Clip 截到最多 max 個字
func Clip(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// ErrNoDB 目標沒有模組資料庫
var ErrNoDB = errors.New("the target store has no module database")

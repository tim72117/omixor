package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// task_origin.go 任務的來源(誰寫過會進到執行裡的內容)。omixor-runner 靠它決定有檔案工具的角色能不能自動執行
// (只自動執行只出自 runner 擁有者的任務;見 service/task_origin.go、runner/README.md)。

// TaskOrigin server 依呼叫者算出的任務來源;只有輸出,只在呼叫者要求時給(TaskFilter.Origin、ClaimInput.Origin)。
// 沒有這個欄位(舊版 server)runner 一律當作「不能證明」
type TaskOrigin struct {
	// Mine 任務與它連到的內容,能證明只出自呼叫者本人
	Mine bool `json:"mine"`
	// Routine 例行排程自己排的(除了排程只有呼叫者寫過);內容出自角色定義,runner 要自己比對本機核可過的版本
	Routine bool `json:"routine,omitempty"`
	// Reason 兩者都不是的原因:Origin* 常數
	Reason string `json:"reason,omitempty"`
	// Digest 任務與它連到的全部內容(遞迴,含留言、子項、決定)的雜湊;空 = server 沒辦法涵蓋全部,不能用來確認
	Digest string `json:"digest,omitempty"`
}

const (
	OriginUnknown = "unknown" // 沒有來源紀錄:舊任務、匯入、角色或系統建立、轉移過、舊版程式改過
	OriginOthers  = "others"  // 有其他人寫過
	OriginLinked  = "linked"  // 連到的任務或 Issue 不能證明只出自本人
)

// runner 不自動執行一個任務的原因(RunnerHeldTask.Reason):上面的 Origin* 加上 runner 本機判斷的
const (
	HoldServer  = "server"  // server 沒有提供來源(舊版)
	HoldRoutine = "routine" // 例行任務的內容和角色目前的例行任務不一樣
	HoldRole    = "role"    // 角色定義還沒在那台電腦核可(或核可後改過)
)

// HoldReasons 全部合法的原因
var HoldReasons = []string{OriginUnknown, OriginOthers, OriginLinked, HoldServer, HoldRoutine, HoldRole}

// RunnerHeldTask 一個等擁有者開始的任務(runner 回報)
type RunnerHeldTask struct {
	TaskID string `json:"taskId"`
	Reason string `json:"reason"`
}

// RoleDigest 角色定義的版本:進系統提示詞的欄位與例行任務(不含 lastRunAt 這類執行紀錄,也不含文件櫃權限)
func RoleDigest(g Agent) string {
	routines := make([][]any, len(g.Routines))
	for i, r := range g.Routines {
		routines[i] = []any{r.ID, r.Title, r.Instructions, r.Priority, r.Kind, r.EveryHours, r.Hour, r.Minute, r.Weekday, r.Enabled}
	}
	sort.Slice(routines, func(i, j int) bool { return routines[i][0].(string) < routines[j][0].(string) })
	return ShortDigest([]any{g.ID, g.Name, g.Role, g.Instructions, routines})
}

// ShortDigest v 的 JSON 的 SHA-256 前 128 位元(十六進位)
func ShortDigest(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

// StartDigest 擁有者確認「開始」的範圍:內容(TaskOrigin.Digest)加上角色定義(RoleDigest)。
// server 在預覽與收指令時算,runner 領取後用領取回應再算一次比對;content 空 = 不能確認
func StartDigest(content, role string) string {
	if content == "" || role == "" {
		return ""
	}
	return ShortDigest([]string{content, role})
}

// ContentPart.Kind:會進到執行裡的一段內容是什麼
const (
	PartTitle        = "title"
	PartInstructions = "instructions"
	PartResult       = "result"
	PartNote         = "note"
	PartLink         = "link"    // 相關連結本身(網址等文字)
	PartBody         = "body"    // Issue、決定、事件的內文
	PartMeta         = "meta"    // 標籤、來源、倉庫等欄位
	PartComment      = "comment" // Issue 留言
	PartItem         = "item"    // 子項
	PartDecision     = "decision"
	PartTimeline     = "timeline" // 事件時間軸
	PartMessage      = "message"  // 頻道訊息
)

// ContentPart 預覽裡的一段內容
type ContentPart struct {
	Kind   string `json:"kind"`
	Ref    string `json:"ref"` // 所屬的任務、Issue、決定、事件或頻道編號
	Author string `json:"author,omitempty"`
	Text   string `json:"text"`
	// Hidden 呼叫者沒有權限看的內容:不附文字
	Hidden bool `json:"hidden,omitempty"`
}

// TaskPreview 開始一個任務之前給人看的全部內容;Digest 綁定看到的版本
type TaskPreview struct {
	Task  AgentTask     `json:"task"`
	Agent Agent         `json:"agent"`
	Parts []ContentPart `json:"parts"` // 任務本身與連到的內容
	// ContentDigest、RoleDigest、Digest(= StartDigest);ContentDigest 空 = 內容多到沒辦法涵蓋,不能從網頁或 start 開始
	ContentDigest string `json:"contentDigest"`
	RoleDigest    string `json:"roleDigest"`
	Digest        string `json:"digest"`
}

// ContentRestriction 能碰檔案的執行所用角色憑證的讀取限制:別人寫的內文只給擁有者開始時已經涵蓋的版本
type ContentRestriction struct {
	Owner string   // 擁有者的 actor id
	Allow []string // 開始時涵蓋(而且擁有者看得到)的內容雜湊(ShortDigest(文字))
}

package model

// 動態牆(誰在什麼時候做了什麼)與畫面的即時更新。動態不另外存一份:由稽核紀錄在讀取時組出來(service/activity.go),
// 所以看得到什麼永遠照「現在」的權限,標題也是現在的值;activity_post 寫的訊息是一筆 action = activity.post 的稽核紀錄。

// ActivityPostAction activity_post 寫進稽核紀錄的 action
const ActivityPostAction = "activity.post"

// 自由訊息的上限與預設
const (
	ActivityTextMax        = 1000
	ActivityDefaultIcon    = "sparkles"
	ActivityDefaultSection = "overview"
	// ActivityDefaultLimit、ActivityMaxLimit 一次讀幾筆(同舊 console 的 activity_history 預設 100、上限放小)
	ActivityDefaultLimit = 50
	ActivityMaxLimit     = 200
)

// ActivitySections 自由訊息可以歸到的頁面
var ActivitySections = []string{"overview", "development", "pipelines", "infrastructure", "monitoring", "incidents", "automation", "cabinet", "channels", "settings"}

// ActivityItem 一筆動態
type ActivityItem struct {
	ID int64 `json:"id"` // 稽核紀錄的流水號;當分頁游標用
	At Time  `json:"at"`
	// Actor 操作者;系統做的或查不到省略
	Actor   *ActorView `json:"actor,omitempty"`
	Action  string     `json:"action"`
	Section string     `json:"section"`
	Icon    string     `json:"icon"`
	Text    string     `json:"text"`
	// Ref 相關項目的編號(Issue key、DOC-n、INC-n);沒有省略
	Ref string `json:"ref,omitempty"`
}

// ActivityPage 一頁動態(新的在前)
type ActivityPage struct {
	Items []ActivityItem `json:"items"`
	// Next 還有更舊的就是下一頁的 before;0 = 沒有了
	Next int64 `json:"next,omitempty"`
}

// ActivityQuery 讀動態的條件
type ActivityQuery struct {
	Before int64 // 只要 id 比它小的;0 = 從最新開始
	Limit  int   // 0 = ActivityDefaultLimit,最多 ActivityMaxLimit
}

// ActivityInput 自由訊息(署名一律是呼叫者本人)
type ActivityInput struct {
	Text    string `json:"text"`
	Icon    string `json:"icon,omitempty"`
	Section string `json:"section,omitempty"`
	// Project 內容屬於哪個專案;受限專案的訊息只有看得到那個專案的人看得到
	Project string `json:"project,omitempty"`
}

package facebook

import (
	"encoding/json"
	"regexp"
	"time"
)

// Graph 資料的寬鬆解碼與輸出格式。缺欄位、null、型別不符都用預設值;輸出給畫面與 MCP,一律英文標籤(畫面自己依 key 換成中文)。

// ---- 寬鬆取值(Graph 回的是任意 JSON)----

func jStr(v any) string {
	s, _ := v.(string)
	return s
}

func jMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func jMaps(v any) []map[string]any {
	l, _ := v.([]any)
	out := make([]map[string]any, 0, len(l))
	for _, x := range l {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func jNum(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

func jInt(v any) int {
	n, _ := jNum(v)
	return int(n)
}

func jOptInt(v any) *int {
	if n, ok := jNum(v); ok {
		i := int(n)
		return &i
	}
	return nil
}

// fbDate 數字(epoch 秒)、2026-11-10T08:00:00+0000 或 ISO 8601
func fbDate(v any) *time.Time {
	if n, ok := jNum(v); ok {
		t := time.Unix(int64(n), 0).UTC()
		return &t
	}
	s, ok := v.(string)
	if !ok {
		return nil
	}
	for _, layout := range []string{"2006-01-02T15:04:05-0700", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			t = t.UTC()
			return &t
		}
	}
	return nil
}

func isoOpt(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

// fbCount {summary:{total_count}} 或 {count}
func fbCount(v any) *int {
	d, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	if s, ok := d["summary"].(map[string]any); ok {
		if n := jOptInt(s["total_count"]); n != nil {
			return n
		}
	}
	return jOptInt(d["count"])
}

// ---- 輸出格式 ----

// Page 一個粉絲專頁
type Page struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Category       string `json:"category"`
	Link           string `json:"link"`
	Picture        string `json:"picture"`
	FanCount       *int   `json:"fanCount"`
	FollowersCount *int   `json:"followersCount"`
	// Error 這個專頁讀不到的原因(其他專頁照常)
	Error string `json:"error,omitempty"`
}

// Post 一則貼文(已發佈或排程中)
type Post struct {
	ID            string   `json:"id"`
	PageID        string   `json:"pageId"`
	Message       string   `json:"message"`
	CreatedTime   *string  `json:"createdTime"`
	ScheduledTime *string  `json:"scheduledTime"`
	Permalink     string   `json:"permalink"`
	Picture       string   `json:"picture"`
	IsPublished   bool     `json:"isPublished"`
	StatusType    string   `json:"statusType"`
	Reactions     *int     `json:"reactions"`
	Comments      *int     `json:"comments"`
	Shares        *int     `json:"shares"`
	Engagement    *int     `json:"engagement"`
	Insights      []Metric `json:"insights"`
}

// Metric 一個成效指標。Meta 會淘汰指標,取不到時 Status 是 unavailable(沒有資料)或 deprecated(已淘汰 / 不再支援),Total 是 null
type Metric struct {
	Key       string             `json:"key"`
	Label     string             `json:"label"`
	Metric    *string            `json:"metric"` // 實際用到的 Graph 指標名稱
	Status    string             `json:"status"` // ok、unavailable、deprecated
	Total     *float64           `json:"total"`
	Values    []Point            `json:"values"`
	Breakdown map[string]float64 `json:"breakdown"` // 例如心情:like、love…
	Note      *string            `json:"note"`
}

// Point 時間序列的一點
type Point struct {
	Date  string  `json:"date"`
	Value float64 `json:"value"`
}

const (
	postFields = "id,message,created_time,permalink_url,full_picture,is_published,status_type," +
		"reactions.summary(total_count).limit(0),comments.summary(total_count).limit(0),shares"
	scheduledFields = "id,message,created_time,scheduled_publish_time,permalink_url,full_picture,is_published"
	pageFields      = "id,name,category,link,fan_count,followers_count,picture{url}"
)

func parsePage(d map[string]any) Page {
	return Page{ID: jStr(d["id"]), Name: jStr(d["name"]), Category: jStr(d["category"]), Link: jStr(d["link"]),
		Picture: jStr(jMap(jMap(d["picture"])["data"])["url"]), FanCount: jOptInt(d["fan_count"]), FollowersCount: jOptInt(d["followers_count"])}
}

func parsePost(d map[string]any, pageID string) Post {
	published := true
	if b, ok := d["is_published"].(bool); ok {
		published = b
	}
	p := Post{ID: jStr(d["id"]), PageID: pageID, Message: jStr(d["message"]), CreatedTime: isoOpt(fbDate(d["created_time"])),
		ScheduledTime: isoOpt(fbDate(d["scheduled_publish_time"])), Permalink: jStr(d["permalink_url"]), Picture: jStr(d["full_picture"]),
		IsPublished: published, StatusType: jStr(d["status_type"]), Reactions: fbCount(d["reactions"]), Comments: fbCount(d["comments"]),
		Shares: fbCount(d["shares"]), Insights: []Metric{}}
	if p.Reactions != nil || p.Comments != nil || p.Shares != nil {
		n := 0
		for _, v := range []*int{p.Reactions, p.Comments, p.Shares} {
			if v != nil {
				n += *v
			}
		}
		p.Engagement = &n
	}
	return p
}

// ---- 成效指標白名單 ----

// periods 專頁成效的期間(白名單)
var periods = []string{"day", "week", "days_28"}

func validPeriod(p string) bool {
	for _, x := range periods {
		if x == p {
			return true
		}
	}
	return false
}

// metricDef 一個要顯示的指標,Candidates 依序嘗試(前面的被淘汰就用後面的)
type metricDef struct {
	Key, Label string
	Candidates []string
	// Latest 期間合計用最後一天(追蹤數這種累計值);其他用加總
	Latest bool
}

var pageMetrics = []metricDef{
	{Key: "reach", Label: "Reach", Candidates: []string{"page_impressions_unique", "page_total_media_view_unique"}},
	{Key: "views", Label: "Views", Candidates: []string{"page_media_view", "page_impressions"}},
	{Key: "engagement", Label: "Post engagements", Candidates: []string{"page_post_engagements"}},
	{Key: "followers", Label: "Followers", Candidates: []string{"page_follows", "page_fans"}, Latest: true},
	{Key: "new_followers", Label: "New followers", Candidates: []string{"page_daily_follows_unique", "page_fan_adds_unique"}},
}

var postMetrics = []metricDef{
	{Key: "reach", Label: "Reach", Candidates: []string{"post_impressions_unique", "post_total_media_view_unique"}},
	{Key: "clicks", Label: "Clicks", Candidates: []string{"post_clicks"}},
	{Key: "reactions", Label: "Reactions", Candidates: []string{"post_reactions_by_type_total"}},
}

// idRe Graph 物件 id(專頁 id 是數字,貼文 id 是 <專頁>_<貼文>);放進路徑前一律檢查
var idRe = regexp.MustCompile(`^[0-9A-Za-z_]{1,100}$`)

func validGraphID(id string) bool { return idRe.MatchString(id) }

package visitors

import (
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"omixor-core/model"
)

// 網站訪客:網站後台的會員與訪客統計(GET <網址>/api/admin/overview?range=…)。
// 欄位與舊 console 的 SiteOverview 相同。缺欄位、null、型別不符都用預設值(Go 的 nil slice 是 null,這裡一律給空陣列)。

type SiteCount struct {
	Count int    `json:"count"`
	Name  string `json:"name"`
}

type SiteGuestEvent struct {
	E string `json:"e"`
	T int    `json:"t"`
}

type SiteLessonStat struct {
	AvgPercent         float64 `json:"avgPercent"`
	Completed          int     `json:"completed"`
	GuestBots          int     `json:"guestBots"`
	GuestFailed        int     `json:"guestFailed"`
	GuestIdleVisibleMs int64   `json:"guestIdleVisibleMs"`
	GuestPlayed        int     `json:"guestPlayed"`
	GuestReady         int     `json:"guestReady"`
	GuestReadyAvgMs    int64   `json:"guestReadyAvgMs"`
	GuestTracked       int     `json:"guestTracked"`
	GuestViews         int     `json:"guestViews"`
	GuestVisitors      int     `json:"guestVisitors"`
	GuestWatchedMs     int64   `json:"guestWatchedMs"`
	Learners           int     `json:"learners"`
	Lesson             string  `json:"lesson"`
}

type SiteGuestVisit struct {
	Device    string           `json:"device"`
	Events    []SiteGuestEvent `json:"events"`
	Lesson    string           `json:"lesson"`
	LoadError string           `json:"loadError"`
	OpenedAt  *model.Time      `json:"openedAt,omitempty"`
	ReadyMs   int              `json:"readyMs"`
	Source    string           `json:"source"`
	VisibleMs int              `json:"visibleMs"`
}

type SitePathStep struct {
	Lesson string `json:"lesson"`
	Played bool   `json:"played"`
}

type SitePathCount struct {
	Count  int            `json:"count"`
	Played int            `json:"played"`
	Steps  []SitePathStep `json:"steps"`
}

type SiteHomeStay struct {
	Device     string      `json:"device"`
	Guest      string      `json:"guest"`
	LastOpened *model.Time `json:"lastOpened,omitempty"`
	LongestMs  int         `json:"longestMs"`
	MaxScroll  int         `json:"maxScroll"`
	Source     string      `json:"source"`
	TotalMs    int64       `json:"totalMs"`
	Visits     int         `json:"visits"`
}

type SiteLoginStats struct {
	Fails            []SiteCount `json:"fails"`
	GoogleErrors     []SiteCount `json:"googleErrors"`
	GoogleFailed     int         `json:"googleFailed"`
	GoogleReady      int         `json:"googleReady"`
	GoogleReadyAvgMs int64       `json:"googleReadyAvgMs"`
	Next             []SiteCount `json:"next"`
	Outcomes         []SiteCount `json:"outcomes"`
	Visits           int         `json:"visits"`
}

type SiteGuestBreakdown struct {
	Devices     []SiteCount      `json:"devices"`
	Errors      []SiteCount      `json:"errors"`
	HomePaths   []SitePathCount  `json:"homePaths"`
	HomeStays   []SiteHomeStay   `json:"homeStays"`
	HomeVisits  int              `json:"homeVisits"`
	IdleVisible []SiteCount      `json:"idleVisible"`
	IdleVisits  []SiteGuestVisit `json:"idleVisits"`
	Login       SiteLoginStats   `json:"login"`
	Sources     []SiteCount      `json:"sources"`
}

type SiteOverview struct {
	ActiveUsers int                `json:"activeUsers"`
	GuestStats  SiteGuestBreakdown `json:"guestStats"`
	Guests      int                `json:"guests"`
	Lessons     []SiteLessonStat   `json:"lessons"`
	Users       int                `json:"users"`
}

// PlayerLessons 有播放器的課(登入門檻 gate:、一般頁面 page: 不算)
func (o SiteOverview) PlayerLessons() []SiteLessonStat {
	out := []SiteLessonStat{}
	for _, l := range o.Lessons {
		if !strings.HasPrefix(l.Lesson, "gate:") && !strings.HasPrefix(l.Lesson, "page:") {
			out = append(out, l)
		}
	}
	return out
}

// Gates 登入門檻被看到幾次(多的在前)
func (o SiteOverview) Gates() []SiteCount {
	out := []SiteCount{}
	for _, l := range o.Lessons {
		if strings.HasPrefix(l.Lesson, "gate:") && l.GuestTracked > 0 {
			out = append(out, SiteCount{Name: strings.TrimPrefix(l.Lesson, "gate:"), Count: l.GuestTracked})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out
}

type SiteFunnel struct {
	Bots    int `json:"bots"`
	Failed  int `json:"failed"`
	Played  int `json:"played"`
	Ready   int `json:"ready"`
	Tracked int `json:"tracked"`
}

// Funnel 訪客漏斗(有播放器的課加總)
func (o SiteOverview) Funnel() SiteFunnel {
	var f SiteFunnel
	for _, l := range o.PlayerLessons() {
		f.Tracked += l.GuestTracked
		f.Ready += l.GuestReady
		f.Played += l.GuestPlayed
		f.Failed += l.GuestFailed
		f.Bots += l.GuestBots
	}
	return f
}

// ---- 寬鬆解碼 ----

// 整數才算,其他用預設值(JSON 數字解出來是 float64)
func looseInt(v any) int {
	if f, ok := v.(float64); ok && f == math.Trunc(f) && math.Abs(f) < 1<<62 {
		return int(f)
	}
	return 0
}

func looseInt64(v any) int64 { return int64(looseInt(v)) }

func looseFloat(v any) float64 {
	f, _ := v.(float64)
	return f
}

func looseStr(v any) string {
	s, _ := v.(string)
	return s
}

func looseBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func looseTime(v any) *model.Time {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return &model.Time{Time: t.UTC()}
}

// looseCounts [{name, count}];陣列裡有一個解不開就整個用預設值(同舊 console)
func looseCounts(v any) []SiteCount {
	out := []SiteCount{}
	arr, ok := v.([]any)
	if !ok {
		return out
	}
	for _, e := range arr {
		m, ok := e.(map[string]any)
		if !ok {
			return []SiteCount{}
		}
		out = append(out, SiteCount{Name: looseStr(m["name"]), Count: looseInt(m["count"])})
	}
	return out
}

// looseObjects 物件陣列;不是陣列或有非物件的元素回 false
func looseObjects(v any) ([]map[string]any, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := []map[string]any{}
	for _, e := range arr {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, false
		}
		out = append(out, m)
	}
	return out, true
}

// mapEach 把物件陣列逐一轉成 T(解不開的陣列給空陣列)
func mapEach[T any](v any, f func(map[string]any) T) []T {
	out := []T{}
	if arr, ok := looseObjects(v); ok {
		for _, m := range arr {
			out = append(out, f(m))
		}
	}
	return out
}

func decodeLesson(m map[string]any) SiteLessonStat {
	return SiteLessonStat{Lesson: looseStr(m["lesson"]), Learners: looseInt(m["learners"]), Completed: looseInt(m["completed"]),
		AvgPercent: looseFloat(m["avgPercent"]), GuestViews: looseInt(m["guestViews"]), GuestVisitors: looseInt(m["guestVisitors"]),
		GuestWatchedMs: looseInt64(m["guestWatchedMs"]), GuestBots: looseInt(m["guestBots"]), GuestTracked: looseInt(m["guestTracked"]),
		GuestReady: looseInt(m["guestReady"]), GuestFailed: looseInt(m["guestFailed"]), GuestPlayed: looseInt(m["guestPlayed"]),
		GuestIdleVisibleMs: looseInt64(m["guestIdleVisibleMs"]), GuestReadyAvgMs: looseInt64(m["guestReadyAvgMs"])}
}

func decodeVisit(m map[string]any) SiteGuestVisit {
	return SiteGuestVisit{Lesson: looseStr(m["lesson"]), Device: looseStr(m["device"]), Source: looseStr(m["source"]), ReadyMs: looseInt(m["readyMs"]),
		LoadError: looseStr(m["loadError"]), VisibleMs: looseInt(m["visibleMs"]), OpenedAt: looseTime(m["openedAt"]),
		Events: mapEach(m["events"], func(e map[string]any) SiteGuestEvent { return SiteGuestEvent{T: looseInt(e["t"]), E: looseStr(e["e"])} })}
}

func decodePath(m map[string]any) SitePathCount {
	return SitePathCount{Count: looseInt(m["count"]), Played: looseInt(m["played"]),
		Steps: mapEach(m["steps"], func(s map[string]any) SitePathStep {
			return SitePathStep{Lesson: looseStr(s["lesson"]), Played: looseBool(s["played"])}
		})}
}

func decodeStay(m map[string]any) SiteHomeStay {
	return SiteHomeStay{Guest: looseStr(m["guest"]), Device: looseStr(m["device"]), Source: looseStr(m["source"]), Visits: looseInt(m["visits"]),
		TotalMs: looseInt64(m["totalMs"]), LongestMs: looseInt(m["longestMs"]), MaxScroll: looseInt(m["maxScroll"]), LastOpened: looseTime(m["lastOpened"])}
}

func decodeLogin(v any) SiteLoginStats {
	m, _ := v.(map[string]any)
	return SiteLoginStats{Visits: looseInt(m["visits"]), Outcomes: looseCounts(m["outcomes"]), Next: looseCounts(m["next"]), Fails: looseCounts(m["fails"]),
		GoogleReady: looseInt(m["googleReady"]), GoogleReadyAvgMs: looseInt64(m["googleReadyAvgMs"]), GoogleFailed: looseInt(m["googleFailed"]),
		GoogleErrors: looseCounts(m["googleErrors"])}
}

// errOverviewFormat 最外層不是物件(對外的訊息,英文)
var errOverviewFormat = errors.New("the website returned an unexpected response format")

// DecodeSiteOverview 寬鬆解碼網站後台的 AdminOverview。最外層不是物件時回錯誤
func DecodeSiteOverview(obj any) (SiteOverview, error) {
	m, ok := obj.(map[string]any)
	if !ok {
		return SiteOverview{}, errOverviewFormat
	}
	g, _ := m["guestStats"].(map[string]any)
	return SiteOverview{
		Users: looseInt(m["users"]), ActiveUsers: looseInt(m["activeUsers"]), Guests: looseInt(m["guests"]),
		Lessons: mapEach(m["lessons"], decodeLesson),
		GuestStats: SiteGuestBreakdown{
			Devices: looseCounts(g["devices"]), Sources: looseCounts(g["sources"]), Errors: looseCounts(g["errors"]), IdleVisible: looseCounts(g["idleVisible"]),
			IdleVisits: mapEach(g["idleVisits"], decodeVisit), HomePaths: mapEach(g["homePaths"], decodePath), HomeStays: mapEach(g["homeStays"], decodeStay),
			HomeVisits: looseInt(g["homeVisits"]), Login: decodeLogin(g["login"]),
		},
	}, nil
}

// ---- 範圍 ----

// siteRanges ?range= 的值(「all」= 全部,對網站不帶 range)
var siteRanges = []string{"all", "30m", "12h", "1d", "7d"}

const defaultRange = "1d"

// validRange 範圍是否在白名單(空字串由呼叫端換成預設)
func validRange(r string) bool {
	for _, x := range siteRanges {
		if x == r {
			return true
		}
	}
	return false
}

// overviewPath 網站後台的路徑;all 不帶 range
func overviewPath(rng string) string {
	if rng == "all" {
		return "/api/admin/overview"
	}
	return "/api/admin/overview?range=" + rng
}

// View 給畫面(REST)的輸出:概況 + 範圍、漏斗、登入門檻、有播放器的課,以及資料的新舊
type View struct {
	SiteOverview
	Range         string           `json:"range"`
	Funnel        SiteFunnel       `json:"funnel"`
	Gates         []SiteCount      `json:"gates"`
	PlayerLessons []SiteLessonStat `json:"playerLessons"`
	FetchedAt     model.Time       `json:"fetchedAt"`
	// Stale 這份資料超過快取時間(上游出錯或限流時只能給舊的);RateLimited 是因為上游限流
	Stale       bool `json:"stale"`
	RateLimited bool `json:"rateLimited"`
	// StaleReason 給舊資料的原因(對外安全的固定句子);資料是新的時沒有
	StaleReason string `json:"staleReason,omitempty"`
}

func newView(o SiteOverview, rng string, at time.Time, stale, limited bool) *View {
	return &View{SiteOverview: o, Range: rng, Funnel: o.Funnel(), Gates: o.Gates(), PlayerLessons: o.PlayerLessons(),
		FetchedAt: model.Time{Time: at}, Stale: stale, RateLimited: limited}
}

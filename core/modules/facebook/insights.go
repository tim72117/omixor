package facebook

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// 專頁與貼文成效(Graph /insights)。Meta 常淘汰指標:每個要顯示的指標有幾個候選名稱,先一次問全部候選;
// Meta 說有指標無效(code 100)就逐一問,問不到的標成 deprecated / unavailable,不讓整頁壞掉。被淘汰的指標這次執行中不再問。

// PageInsights 一個專頁的成效
type PageInsights struct {
	PageID         string   `json:"pageId"`
	PageName       string   `json:"pageName"`
	Period         string   `json:"period"`
	FanCount       *int     `json:"fanCount"`
	FollowersCount *int     `json:"followersCount"`
	Since          *string  `json:"since,omitempty"`
	Until          *string  `json:"until,omitempty"`
	Metrics        []Metric `json:"metrics"`
	Error          string   `json:"error,omitempty"`
	Fresh
}

// InsightsResult GET insights 與 fb_insights 的輸出
type InsightsResult struct {
	Pages []PageInsights `json:"pages"`
}

// InsightsQuery 成效查詢
type InsightsQuery struct {
	Page    string
	Period  string // day、week、days_28;預設 day
	Days    int    // 1 到 90,預設 28
	Refresh bool
}

// Insights 專頁成效:期間合計與時間序列
func (a *app) Insights(ctx context.Context, p *model.Principal, org string, q InsightsQuery) (*InsightsResult, error) {
	period := q.Period
	if period == "" {
		period = "day"
	}
	if !validPeriod(period) {
		return nil, errPeriod
	}
	days := q.Days
	if days == 0 {
		days = 28
	}
	days = min(90, max(1, days))
	sc, err := a.resolve(ctx, p, org)
	if err != nil {
		return nil, err
	}
	ts, err := a.targets(ctx, sc, q.Page)
	if err != nil {
		return nil, err
	}
	known := a.known(sc)
	type loaded struct {
		Since, Until time.Time
		Metrics      []Metric
	}
	out := &InsightsResult{Pages: make([]PageInsights, 0, len(ts))}
	err = perPage(ctx, a, sc, ts, insightsTTL, q.Refresh,
		func(t target) string { return sc.key("insights", t.ID, period, strconv.Itoa(days)) },
		func(c context.Context, t target) (loaded, error) {
			until := a.now()
			since := until.Add(-time.Duration(days) * 24 * time.Hour)
			m, err := a.fetchMetrics(c, sc.g, t.Token, t.ID, pageMetrics, url.Values{
				"period": {period}, "since": {strconv.FormatInt(since.Unix(), 10)}, "until": {strconv.FormatInt(until.Unix(), 10)},
			}, period == "day")
			return loaded{since, until, m}, err
		},
		func(t target, v loaded, fr Fresh, msg string) {
			pi := PageInsights{PageID: t.ID, PageName: t.Name, Period: period, Metrics: nonNil(v.Metrics), Error: msg, Fresh: fr}
			if pg, ok := known[t.ID]; ok {
				pi.FanCount, pi.FollowersCount = pg.FanCount, pg.FollowersCount
			}
			if msg == "" {
				pi.Since, pi.Until = isoOpt(&v.Since), isoOpt(&v.Until)
			}
			out.Pages = append(out.Pages, pi)
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

var errPeriod = service.Fail(400, "period must be one of %s", strings.Join(periods, ", "))

type point struct {
	date  *time.Time
	value any
}

// insightValues insights 的 data 陣列 → 指標名稱 → 每天的值(數字)或分類(心情)
func insightValues(data []map[string]any) map[string][]point {
	out := map[string][]point{}
	for _, m := range data {
		name := jStr(m["name"])
		for _, v := range jMaps(m["values"]) {
			if value, ok := v["value"]; ok {
				out[name] = append(out[name], point{fbDate(v["end_time"]), value})
			}
		}
	}
	return out
}

func (a *app) isDead(metric string) bool {
	a.deadMu.Lock()
	defer a.deadMu.Unlock()
	return a.dead[metric]
}

func (a *app) markDead(metric string) {
	a.deadMu.Lock()
	a.dead[metric] = true
	a.deadMu.Unlock()
}

// fetchMetrics 讀 objectID 的 /insights(query 帶 period 等),照 defs 整理成指標清單。
// 權杖失效、限流、連不上這類「整個都不能用」的錯誤直接回傳;指標無效(淘汰)只影響那個指標
func (a *app) fetchMetrics(ctx context.Context, g graph, token, objectID string, defs []metricDef, q url.Values, sumDaily bool) ([]Metric, error) {
	var ask []string
	seen := map[string]bool{}
	for _, d := range defs {
		for _, c := range d.Candidates {
			if !seen[c] && !a.isDead(c) {
				seen[c] = true
				ask = append(ask, c)
			}
		}
	}
	withMetric := func(m string) url.Values {
		v := url.Values{"metric": {m}}
		for k, x := range q {
			v[k] = x
		}
		return v
	}
	get := func(m string) (map[string][]point, error) {
		r, err := g.get(ctx, token, "/"+objectID+"/insights", withMetric(m))
		if err != nil {
			return nil, err
		}
		return insightValues(jMaps(r["data"])), nil
	}
	values := map[string][]point{}
	failed := map[string]*graphErr{}
	if len(ask) > 0 {
		all, err := get(strings.Join(ask, ","))
		if err == nil {
			values = all
		} else if ge, ok := asGraph(err); !ok || ge.tokenProblem() || ge.limited {
			return nil, err
		} else {
			// 有指標被淘汰(code 100)或沒權限:逐一問,能拿到的照樣顯示
			for _, m := range ask {
				one, err := get(m)
				if err != nil {
					ge, ok := asGraph(err)
					if !ok || ge.tokenProblem() || ge.limited {
						return nil, err
					}
					failed[m] = ge
					if ge.invalidMetric() {
						a.markDead(m)
					}
					continue
				}
				for k, v := range one {
					if _, has := values[k]; !has {
						values[k] = v
					}
				}
			}
		}
	}
	out := make([]Metric, 0, len(defs))
	for _, def := range defs {
		out = append(out, buildMetric(def, values, failed, sumDaily, a.now()))
	}
	return out, nil
}

// buildMetric 一個指標:候選裡第一個有資料的;沒有的話看是被淘汰還是沒資料
func buildMetric(def metricDef, values map[string][]point, failed map[string]*graphErr, sumDaily bool, now time.Time) Metric {
	for _, c := range def.Candidates {
		if len(values[c]) == 0 {
			continue
		}
		name := c
		m := Metric{Key: def.Key, Label: def.Label, Metric: &name, Status: "ok", Values: []Point{}}
		breakdown := map[string]float64{}
		for _, v := range values[c] {
			if n, ok := jNum(v.value); ok {
				d := now
				if v.date != nil {
					d = *v.date
				}
				m.Values = append(m.Values, Point{Date: d.UTC().Format(time.RFC3339), Value: n})
			} else if dict, ok := v.value.(map[string]any); ok {
				for k, x := range dict {
					if n, ok := jNum(x); ok {
						breakdown[k] += n
					}
				}
			}
		}
		switch {
		case len(breakdown) > 0:
			m.Breakdown = breakdown
			sum := 0.0
			for _, v := range breakdown {
				sum += v
			}
			m.Total = &sum
		case def.Latest || !sumDaily:
			if n := len(m.Values); n > 0 {
				v := m.Values[n-1].Value
				m.Total = &v
			}
		default:
			sum := 0.0
			for _, v := range m.Values {
				sum += v.Value
			}
			m.Total = &sum
		}
		return m
	}
	for _, c := range def.Candidates {
		if ge, ok := failed[c]; ok {
			status := "unavailable"
			if ge.invalidMetric() {
				status = "deprecated"
			}
			note := ge.Error()
			return Metric{Key: def.Key, Label: def.Label, Status: status, Values: []Point{}, Note: &note}
		}
	}
	note := "Meta returned no data for this metric"
	return Metric{Key: def.Key, Label: def.Label, Status: "unavailable", Values: []Point{}, Note: &note}
}

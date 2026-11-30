package integrations

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"omixor-core/model"
)

// 解析 Google API 的 JSON(Cloud Run v2、Cloud Logging、Cloud Monitoring)與組查詢字串的純函式;沒有網路、沒有狀態。

// ---- JSON 小工具(Google 的 int64 常用字串;欄位型別不對就當沒有) ----

func gjStr(v any) string {
	s, _ := v.(string)
	return s
}

func gjNum(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// gjInt 數字,或可以轉成整數的字串
func gjInt(v any) int {
	if f, ok := gjNum(v); ok {
		return int(f)
	}
	if s, ok := v.(string); ok {
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
	}
	return 0
}

func gjMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// gjMaps 物件陣列;不是物件陣列時回 nil
func gjMaps(v any) []map[string]any {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(arr))
	for _, e := range arr {
		m, ok := e.(map[string]any)
		if !ok {
			return nil
		}
		out = append(out, m)
	}
	return out
}

// gcpDate Google 的時間常有 9 位小數;只取到毫秒。解析不了回 nil
func gcpDate(v any) *model.Time {
	s := gjStr(v)
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return &model.Time{Time: t.Truncate(time.Millisecond)}
}

// ---- Cloud Run ----

func gcpParseService(d map[string]any) GCPService {
	cond, tmpl := gjMap(d["terminalCondition"]), gjMap(d["template"])
	image := ""
	if cs := gjMaps(tmpl["containers"]); len(cs) > 0 {
		image = gjStr(cs[0]["image"])
	}
	traffic := []GCPTraffic{}
	for _, t := range gjMaps(d["trafficStatuses"]) {
		rev := gcpLastPart(gjStr(t["revision"]))
		if rev == "" {
			rev = "latest"
		}
		traffic = append(traffic, GCPTraffic{Revision: rev, Percent: gjInt(t["percent"]), Tag: gjStr(t["tag"])})
	}
	s := GCPService{ID: gcpLastPart(gjStr(d["name"])), URL: gjStr(d["uri"]), Ready: gjStr(cond["state"]) == "CONDITION_SUCCEEDED",
		State: gjStr(cond["state"]), Message: gjStr(cond["message"]), LatestReady: gcpLastPart(gjStr(d["latestReadyRevision"])),
		LatestCreated: gcpLastPart(gjStr(d["latestCreatedRevision"])), Image: image, ImageTag: gcpImageTag(image),
		MaxInstances: gjInt(gjMap(tmpl["scaling"])["maxInstanceCount"]), UpdatedAt: gcpDate(d["updateTime"]),
		LastModifier: gjStr(d["lastModifier"]), Traffic: traffic}
	s.RolloutPending = s.rolloutPending()
	return s
}

func gcpParseRevision(d map[string]any) GCPRevision {
	var ready map[string]any
	for _, c := range gjMaps(d["conditions"]) {
		if gjStr(c["type"]) == "Ready" {
			ready = c
			break
		}
	}
	image := ""
	if cs := gjMaps(d["containers"]); len(cs) > 0 {
		image = gjStr(cs[0]["image"])
	}
	return GCPRevision{ID: gcpLastPart(gjStr(d["name"])), CreatedAt: gcpDate(d["createTime"]), Image: image, ImageTag: gcpImageTag(image),
		Ready: ready != nil && gjStr(ready["state"]) == "CONDITION_SUCCEEDED", Message: gjStr(ready["message"])}
}

func gcpParseExecution(d map[string]any) GCPExecution {
	var failed map[string]any
	for _, c := range gjMaps(d["conditions"]) {
		if gjStr(c["state"]) == "CONDITION_FAILED" {
			failed = c
			break
		}
	}
	return GCPExecution{ID: gcpLastPart(gjStr(d["name"])), CreatedAt: gcpDate(d["createTime"]), StartedAt: gcpDate(d["startTime"]),
		CompletedAt: gcpDate(d["completionTime"]), Succeeded: gjInt(d["succeededCount"]), Failed: gjInt(d["failedCount"]),
		Running: gjInt(d["runningCount"]), Cancelled: gjInt(d["cancelledCount"]), Tasks: max(1, gjInt(d["taskCount"])),
		Message: gjStr(failed["message"])}.finish()
}

// gcpParseJobSummary Job 列表裡的 latestCreatedExecution 只有摘要(completionStatus),換算成計數
func gcpParseJobSummary(e map[string]any) GCPExecution {
	x := gcpParseExecution(e)
	switch gjStr(e["completionStatus"]) {
	case "EXECUTION_FAILED":
		x.Failed = max(1, x.Failed)
	case "EXECUTION_SUCCEEDED":
		x.Succeeded = max(x.Tasks, x.Succeeded)
	case "EXECUTION_CANCELLED":
		x.Cancelled = max(1, x.Cancelled)
	}
	return x.finish()
}

// ---- Cloud Logging ----

func gcpParseLogEntry(d map[string]any) GCPLogEntry {
	labels := gjMap(gjMap(d["resource"])["labels"])
	http, hasHTTP := d["httpRequest"].(map[string]any)
	e := GCPLogEntry{ID: gjStr(d["insertId"]), Timestamp: gcpDate(d["timestamp"]), Severity: gjStr(d["severity"]), Text: gcpLogText(d, http),
		Resource: gjStr(labels["service_name"]), Revision: gjStr(labels["revision_name"]),
		Method: gjStr(http["requestMethod"]), RequestURL: gjStr(http["requestUrl"]), Latency: gjStr(http["latency"])}
	if e.Severity == "" {
		e.Severity = "DEFAULT"
	}
	if e.Resource == "" {
		e.Resource = gjStr(labels["job_name"])
	}
	if hasHTTP {
		st := gjInt(http["status"])
		e.HTTPStatus = &st
	}
	return e
}

// gcpLogText textPayload,其次 jsonPayload 的 message / msg(沒有就整個 JSON),最後 HTTP 請求摘要
func gcpLogText(d, http map[string]any) string {
	if text := gjStr(d["textPayload"]); text != "" {
		return text
	}
	if j, ok := d["jsonPayload"].(map[string]any); ok {
		for _, k := range []string{"message", "msg"} {
			if t := gjStr(j[k]); t != "" {
				return t
			}
		}
		b, _ := json.Marshal(j) // key 排序;同 console(Swift .sortedKeys)
		return string(b)
	}
	if http != nil {
		return fmt.Sprintf("%s %s -> %d", gjStr(http["requestMethod"]), gjStr(http["requestUrl"]), gjInt(http["status"]))
	}
	return ""
}

// gcpQuote Logging 篩選字串的字面值:跳脫反斜線與雙引號
func gcpQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// gcpLogFilter service 或 job 擇一(都沒有 = 專案內全部 Cloud Run;讀取端不用這種)
func gcpLogFilter(service, job, severity string, since time.Time, contains string) string {
	var f []string
	switch {
	case service != "":
		f = append(f, `resource.type="cloud_run_revision" AND resource.labels.service_name=`+gcpQuote(service))
	case job != "":
		f = append(f, `resource.type="cloud_run_job" AND resource.labels.job_name=`+gcpQuote(job))
	default:
		f = append(f, `(resource.type="cloud_run_revision" OR resource.type="cloud_run_job")`)
	}
	if severity != "" && severity != "DEFAULT" {
		f = append(f, "severity>="+severity) // severity 已對照 GCPSeverities
	}
	f = append(f, "timestamp>="+gcpQuote(since.UTC().Format(time.RFC3339)))
	if contains != "" {
		f = append(f, gcpQuote(contains))
	}
	return strings.Join(f, " AND ")
}

// ---- Cloud Monitoring ----

// gcpPoints timeSeries → 點;series 取 groupBy 的標籤值(沒有就用 fallback);依時間排序
func gcpPoints(obj any, label, fallback string) []GCPPoint {
	out := []GCPPoint{}
	for _, ts := range gjMaps(gjMap(obj)["timeSeries"]) {
		name := fallback
		if s := gjStr(gjMap(gjMap(ts["metric"])["labels"])[label]); label != "" && s != "" {
			name = s
		}
		for _, p := range gjMaps(ts["points"]) {
			t := gcpDate(gjMap(p["interval"])["endTime"])
			v, ok := p["value"].(map[string]any)
			if t == nil || !ok {
				continue
			}
			value, isNum := gjNum(v["doubleValue"])
			if !isNum {
				value = float64(gjInt(v["int64Value"]))
			}
			out = append(out, GCPPoint{Time: *t, Series: name, Value: value})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time.Time) })
	return out
}

// gcpAlignPeriod 對齊週期(秒):6 小時內 5 分鐘、48 小時內 1 小時、更長 6 小時
func gcpAlignPeriod(hours int) int {
	switch {
	case hours <= 6:
		return 300
	case hours <= 48:
		return 3600
	}
	return 6 * 3600
}

// gcpSeriesQuery Cloud Monitoring timeSeries 的查詢字串(不含 ?)
func gcpSeriesQuery(metric, service string, hours int, aligner, reducer, groupBy string, end time.Time) string {
	iso := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	q := url.Values{}
	q.Set("filter", `metric.type="`+metric+`" AND resource.labels.service_name=`+gcpQuote(service))
	q.Set("interval.startTime", iso(end.Add(-time.Duration(hours)*time.Hour)))
	q.Set("interval.endTime", iso(end))
	q.Set("aggregation.alignmentPeriod", fmt.Sprintf("%ds", gcpAlignPeriod(hours)))
	q.Set("aggregation.perSeriesAligner", aligner)
	if reducer != "" {
		q.Set("aggregation.crossSeriesReducer", reducer)
	}
	if groupBy != "" {
		q.Set("aggregation.groupByFields", groupBy)
	}
	return strings.ReplaceAll(q.Encode(), "+", "%20")
}

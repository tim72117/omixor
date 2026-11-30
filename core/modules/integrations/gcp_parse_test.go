package integrations

import (
	"encoding/json"
	"errors"
	"net/http"
	"omixor-core/egress"
	"reflect"
	"strings"
	"testing"
	"time"
)

// 純解析與格式化(從 console 的 gcp.go 搬來的行為)

func parseJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestGCPNameHelpers(t *testing.T) {
	if got := gcpLastPart("projects/p/locations/r/services/api"); got != "api" {
		t.Fatal(got)
	}
	if got := gcpLastPart("///"); got != "///" {
		t.Fatal("全是斜線:原樣", got)
	}
	for in, want := range map[string]string{
		"gcr.io/p/api:v1.2.3-long-tag-name":        "v1.2.3-long-",
		"gcr.io/p/api@sha256:0123456789abcdef0123": "sha256:0123456789ab",
		"localhost:5000/api":                       "api",
		"api":                                      "api",
	} {
		if got := gcpImageTag(in); got != want {
			t.Errorf("gcpImageTag(%q) = %q, want %q", in, got, want)
		}
	}
	if got := gcpConsoleURL("p-one", "asia-east1", "api", ""); got != "https://console.cloud.google.com/run/detail/asia-east1/api/metrics?project=p-one" {
		t.Fatal(got)
	}
	if got := gcpConsoleURL("p-one", "asia-east1", "", "j"); !strings.Contains(got, "/run/jobs/details/asia-east1/j/executions") {
		t.Fatal(got)
	}
}

func TestGCPDate(t *testing.T) {
	d := gcpDate("2026-05-01T10:00:00.123456789Z")
	if d == nil || d.UnixMilli()%1000 != 123 || d.Nanosecond() != 123000000 {
		t.Fatalf("只取到毫秒:%v", d)
	}
	for _, bad := range []any{nil, "", "not a time", 42} {
		if gcpDate(bad) != nil {
			t.Fatalf("%v 應該是 nil", bad)
		}
	}
}

func TestGCPParseService(t *testing.T) {
	s := gcpParseService(parseJSON(t, svcJSON("api", "api-00003", "api-00002")))
	if s.ID != "api" || s.LatestReady != "api-00002" || s.LatestCreated != "api-00003" || !s.Ready || !s.RolloutPending ||
		s.ImageTag != "v2" || s.MaxInstances != 5 || s.URL != "https://api.run.app" || s.UpdatedAt == nil {
		t.Fatalf("%+v", s)
	}
	ok := gcpParseService(parseJSON(t, svcJSON("api", "api-00002", "api-00002")))
	if ok.RolloutPending {
		t.Fatal("兩個版本一樣不是部署中")
	}
	tr := gcpParseService(parseJSON(t, `{"name":"x/services/s","trafficStatuses":[{"percent":100,"revision":"x/revisions/s-1","tag":"prod"},{"percent":"0"}]}`))
	if len(tr.Traffic) != 2 || tr.Traffic[0] != (GCPTraffic{Percent: 100, Revision: "s-1", Tag: "prod"}) || tr.Traffic[1].Revision != "latest" || tr.Ready {
		t.Fatalf("%+v", tr)
	}
}

func TestGCPParseExecutionStatus(t *testing.T) {
	cases := []struct {
		name, js, want string
		dur            int
	}{
		{"pending", `{"name":"e/1","taskCount":1}`, "pending", -1},
		{"running", `{"name":"e/1","taskCount":2,"runningCount":1}`, "running", -1},
		{"succeeded", `{"name":"e/1","taskCount":2,"succeededCount":2,"startTime":"2026-05-01T10:00:00Z","completionTime":"2026-05-01T10:00:30Z"}`, "succeeded", 30},
		{"failed", `{"name":"e/1","taskCount":2,"succeededCount":1,"failedCount":1,"completionTime":"2026-05-01T10:00:30Z","createTime":"2026-05-01T10:00:00Z"}`, "failed", 30},
		{"cancelled", `{"name":"e/1","taskCount":2,"succeededCount":1,"cancelledCount":1,"completionTime":"2026-05-01T10:00:30Z"}`, "cancelled", -1},
		{"taskCount 缺值當 1", `{"name":"e/1","succeededCount":"1","completionTime":"2026-05-01T10:00:30Z"}`, "succeeded", -1},
	}
	for _, c := range cases {
		x := gcpParseExecution(parseJSON(t, c.js))
		if x.Status != c.want {
			t.Errorf("%s: status %q want %q", c.name, x.Status, c.want)
		}
		if c.dur >= 0 && (x.DurationSeconds == nil || *x.DurationSeconds != c.dur) {
			t.Errorf("%s: duration %v want %d", c.name, x.DurationSeconds, c.dur)
		}
		if c.dur < 0 && c.name != "cancelled" && c.name != "taskCount 缺值當 1" && x.DurationSeconds != nil {
			t.Errorf("%s: 沒完成不該有 duration", c.name)
		}
	}
}

func TestGCPParseJobSummary(t *testing.T) {
	for st, want := range map[string]string{"EXECUTION_FAILED": "failed", "EXECUTION_SUCCEEDED": "succeeded", "EXECUTION_CANCELLED": "cancelled"} {
		x := gcpParseJobSummary(parseJSON(t, `{"name":"e/x","completionTime":"2026-05-01T10:00:30Z","completionStatus":"`+st+`","taskCount":3}`))
		if x.Status != want {
			t.Errorf("%s → %s want %s", st, x.Status, want)
		}
	}
}

func TestGCPParseRevision(t *testing.T) {
	r := gcpParseRevision(parseJSON(t, `{"name":"a/revisions/r-1","createTime":"2026-05-01T00:00:00Z","containers":[{"image":"i:v9"}],"conditions":[{"type":"Active"},{"type":"Ready","state":"CONDITION_FAILED","message":"no"}]}`))
	if r.ID != "r-1" || r.Ready || r.Message != "no" || r.ImageTag != "v9" || r.CreatedAt == nil {
		t.Fatalf("%+v", r)
	}
}

func TestGCPLogText(t *testing.T) {
	cases := []struct{ name, js, want string }{
		{"text", `{"textPayload":"boom","jsonPayload":{"message":"x"}}`, "boom"},
		{"json message", `{"jsonPayload":{"message":"hello","other":1}}`, "hello"},
		{"json msg", `{"jsonPayload":{"msg":"hi"}}`, "hi"},
		{"json 整個", `{"jsonPayload":{"b":2,"a":1}}`, `{"a":1,"b":2}`},
		{"http", `{"httpRequest":{"requestMethod":"GET","requestUrl":"https://x/y","status":503}}`, "GET https://x/y -> 503"},
		{"空", `{}`, ""},
	}
	for _, c := range cases {
		d := parseJSON(t, c.js)
		if got := gcpLogText(d, gjMap(d["httpRequest"])); got != c.want {
			t.Errorf("%s: %q want %q", c.name, got, c.want)
		}
	}
	e := gcpParseLogEntry(parseJSON(t, `{"insertId":"i1","timestamp":"2026-05-01T10:00:00Z","resource":{"labels":{"job_name":"nightly"}},"httpRequest":{"status":"500"}}`))
	if e.ID != "i1" || e.Severity != "DEFAULT" || e.Resource != "nightly" || e.HTTPStatus == nil || *e.HTTPStatus != 500 {
		t.Fatalf("%+v", e)
	}
}

func TestGCPLogFilter(t *testing.T) {
	since := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	f := gcpLogFilter("api", "", "ERROR", since, `say "hi" \ there`)
	for _, want := range []string{`resource.type="cloud_run_revision"`, `resource.labels.service_name="api"`, `severity>=ERROR`,
		`timestamp>="2026-05-01T00:00:00Z"`, `"say \"hi\" \\ there"`} {
		if !strings.Contains(f, want) {
			t.Errorf("缺 %s:%s", want, f)
		}
	}
	if j := gcpLogFilter("", "nightly", "DEFAULT", since, ""); strings.Contains(j, "severity") || !strings.Contains(j, `resource.labels.job_name="nightly"`) {
		t.Fatal(j)
	}
	if gcpQuote(`a"b`) != `"a\"b"` {
		t.Fatal(gcpQuote(`a"b`))
	}
}

func TestGCPSeriesQueryAndPeriod(t *testing.T) {
	for h, want := range map[int]int{1: 300, 6: 300, 7: 3600, 48: 3600, 49: 21600, 720: 21600} {
		if got := gcpAlignPeriod(h); got != want {
			t.Errorf("hours %d → %d want %d", h, got, want)
		}
	}
	end := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	q := gcpSeriesQuery("run.googleapis.com/request_count", `a"b`, 24, "ALIGN_DELTA", "REDUCE_SUM", "metric.labels.response_code_class", end)
	for _, want := range []string{"interval.startTime=2026-04-30T12%3A00%3A00Z", "interval.endTime=2026-05-01T12%3A00%3A00Z",
		"aggregation.alignmentPeriod=3600s", "aggregation.perSeriesAligner=ALIGN_DELTA", "aggregation.crossSeriesReducer=REDUCE_SUM",
		"aggregation.groupByFields=metric.labels.response_code_class", "metric.type%3D%22run.googleapis.com%2Frequest_count%22", `%5C%22b%22`} {
		if !strings.Contains(q, want) {
			t.Errorf("缺 %s:%s", want, q)
		}
	}
	if strings.Contains(q, "+") {
		t.Fatal("空白要編成 %20")
	}
	if no := gcpSeriesQuery("m", "s", 1, "ALIGN_MAX", "", "", end); strings.Contains(no, "crossSeriesReducer") || strings.Contains(no, "groupByFields") {
		t.Fatal(no)
	}
}

func TestGCPPointsAndTotals(t *testing.T) {
	obj := parseJSON(t, `{"timeSeries":[
		{"metric":{"labels":{"response_code_class":"5xx"}},"points":[{"interval":{"endTime":"2026-05-01T11:00:00Z"},"value":{"int64Value":"10"}},{"interval":{"endTime":"bad"},"value":{"int64Value":"1"}}]},
		{"metric":{"labels":{"response_code_class":"2xx"}},"points":[{"interval":{"endTime":"2026-05-01T10:00:00Z"},"value":{"doubleValue":90.5}}]},
		{"metric":{},"points":[{"interval":{"endTime":"2026-05-01T09:00:00Z"},"value":{"int64Value":4}}]}]}`)
	ps := gcpPoints(obj, "response_code_class", "other")
	if len(ps) != 3 || ps[0].Series != "other" || ps[1].Series != "2xx" || ps[1].Value != 90.5 || ps[2].Series != "5xx" || ps[2].Value != 10 {
		t.Fatalf("依時間排序、壞點略過:%+v", ps)
	}
	m := GCPMetrics{Hours: 24, Requests: ps, LatencyP95: []GCPPoint{{Value: 12.4}, {Value: 99.6}}, Instances: []GCPPoint{{Value: 3}, {Value: 7}}}
	r := newGCPMetricsResult(m)
	if r.Totals.Requests != 104 || r.Totals.Req2xx != 90 || r.Totals.Req5xx != 10 || r.Totals.MaxP95ms != 100 || r.Totals.MaxInstances != 7 || r.Totals.ErrorRate5xx != 0.0962 {
		t.Fatalf("%+v", r.Totals)
	}
	if (newGCPMetricsResult(GCPMetrics{}).Totals != GCPMetricsTotals{}) {
		t.Fatal("空資料全是 0")
	}
}

func TestGCPStatusError(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	resp := func(status int, body string, h ...string) *egress.Response {
		hd := http.Header{}
		for i := 0; i+1 < len(h); i += 2 {
			hd.Set(h[i], h[i+1])
		}
		return &egress.Response{Status: status, Header: hd, Body: []byte(body)}
	}
	var rl *gcpRateLimit
	if err := gcpStatusError(resp(429, `{}`, "Retry-After", "30"), now); !errors.As(err, &rl) || rl.Wait != 30*time.Second {
		t.Fatalf("429:%v", err)
	}
	if err := gcpStatusError(resp(403, `{"error":{"status":"RESOURCE_EXHAUSTED","message":"quota"}}`), now); !errors.As(err, &rl) {
		t.Fatalf("403 配額:%v", err)
	}
	if err := gcpStatusError(resp(403, `{"error":{"errors":[{"reason":"rateLimitExceeded"}]}}`), now); !errors.As(err, &rl) {
		t.Fatalf("403 rateLimitExceeded:%v", err)
	}
	for _, c := range []struct {
		status int
		body   string
		code   int
		has    string
	}{
		{401, `{}`, 502, "access token"},
		{403, `{"error":{"message":"API not enabled"}}`, 502, "roles/viewer"},
		{403, `{"error":{"message":"API not enabled"}}`, 502, "API not enabled"},
		{404, `{}`, 404, "project id, region"},
		{500, `{"error":{"message":"internal"}}`, 502, "HTTP 500"},
	} {
		err := gcpStatusError(resp(c.status, c.body), now)
		se := asServiceError(err)
		if se == nil || se.Code != c.code || !strings.Contains(se.Msg, c.has) {
			t.Errorf("%d: %v", c.status, err)
		}
	}
	// 上游說明裡的機密被遮;500 不帶上游內容
	msg := gcpStatusError(resp(403, `{"error":{"message":"denied Authorization: Bearer ya29.SECRETSECRETSECRET and password=hunter2"}}`), now).Error()
	if strings.Contains(msg, "SECRETSECRET") || strings.Contains(msg, "hunter2") {
		t.Fatal("機密外流:", msg)
	}
	if strings.Contains(gcpStatusError(resp(500, `{"error":{"message":"internal detail"}}`), now).Error(), "internal detail") {
		t.Fatal("500 不帶上游內容")
	}
}

func TestGCPLogQueryNormalize(t *testing.T) {
	q, err := GCPLogQuery{Service: " api ", Severity: "warning", Hours: 99999, Limit: 99999}.normalize()
	if err != nil || q.Service != "api" || q.Severity != "WARNING" || q.Hours != 720 || q.Limit != 500 {
		t.Fatalf("%+v %v", q, err)
	}
	d, _ := GCPLogQuery{Job: "j"}.normalize()
	if d.Severity != "ERROR" || d.Hours != 24 || d.Limit != 50 {
		t.Fatalf("預設:%+v", d)
	}
	if n, _ := (GCPLogQuery{Job: "j", Hours: -5, Limit: -1}).normalize(); n.Hours != 1 || n.Limit != 1 {
		t.Fatalf("負數夾到 1:%+v", n)
	}
	for _, bad := range []GCPLogQuery{{}, {Service: "a", Job: "b"}, {Service: "a", Severity: "LOUD"}, {Service: "a", Contains: strings.Repeat("x", 201)}} {
		if _, err := bad.normalize(); asServiceError(err) == nil || asServiceError(err).Code != 400 {
			t.Errorf("%+v 應該 400:%v", bad, err)
		}
	}
}

func TestParseGCPProjects(t *testing.T) {
	got, err := ParseGCPProjects(" org1=proj-aaa, proj-bbb ;org2=proj-ccc;")
	want := GCPAllowList{"org1": {"proj-aaa", "proj-bbb"}, "org2": {"proj-ccc"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %v", got, err)
	}
	if !got.Allows("org1", "proj-bbb") || got.Allows("org1", "proj-ccc") || got.Allows("org3", "proj-aaa") {
		t.Fatal("Allows")
	}
	if empty, err := ParseGCPProjects("  "); err != nil || len(empty) != 0 {
		t.Fatal("空字串 = 沒有任何組織", empty, err)
	}
	if dup, _ := ParseGCPProjects("o=proj-aaa,proj-aaa,proj-aaa"); len(dup["o"]) != 1 {
		t.Fatal("專案去重", dup)
	}
	p := got.Projects("org1")
	p[0] = "changed"
	if got["org1"][0] != "proj-aaa" {
		t.Fatal("Projects 要回複本")
	}
	for _, bad := range []string{
		"org1", "org1:proj-aaa", "=proj-aaa", "org1=", "org1=proj-aaa,", "org1=,proj-aaa", "org1=PROJ-AAA", "org1=a", "org1=proj_aaa",
		"org1=proj-aaa;org1=proj-bbb", "bad org=proj-aaa", "org1=proj-aaa proj-bbb", "org1=proj-aaa-",
	} {
		if _, err := ParseGCPProjects(bad); err == nil {
			t.Errorf("%q 應該是格式錯誤", bad)
		}
	}
}

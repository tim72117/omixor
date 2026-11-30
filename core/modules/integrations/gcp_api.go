package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"omixor-core/egress"
	"sort"
	"strings"
	"time"

	"omixor-core/model"
	"omixor-core/redact"
	"omixor-core/service"
)

// GCP 唯讀讀取:Cloud Run v2(服務、版本、Job、執行)、Cloud Logging(entries:list 是 POST,但只讀)、
// Cloud Monitoring(timeSeries)。只讀範圍;不部署、不改流量、不執行 Job。
//
// 權限:組織成員讀,而且只能讀設定好的專案、服務與 Job。用 ADC(伺服器的執行身分)時專案還要在伺服器的允許清單。

const (
	gcpListPage     = 100
	gcpPageSmall    = 10 // 版本、執行只看最近幾筆
	gcpDefaultHours = 24
	gcpMaxHours     = 720
	gcpDefaultLogs  = 50
	gcpMaxLogs      = 500
	gcpMaxContains  = 200
	gcpMaxLogText   = 4000
)

var errGCPRateLimited = service.Fail(429, "Google Cloud API quota or rate limit reached; retry later")

// gcpReader GCP 讀取(含快取)
type gcpReader struct {
	deps   gcpDeps
	tokens *gcpTokens
	cache  *gcpCache
	ep     gcpEndpoints
}

func newGCPReader(deps gcpDeps) *gcpReader {
	return &gcpReader{deps: deps, tokens: newGCPTokens(deps), cache: newGCPCache(deps.now), ep: deps.endpoints()}
}

// gcpScope 一次讀取的範圍:已驗證權限與設定,帶著 token
type gcpScope struct {
	org   string
	set   GCPSettings
	token string
}

func (s gcpScope) runBase() string {
	return "/v2/projects/" + url.PathEscape(s.set.Project) + "/locations/" + url.PathEscape(s.set.Region)
}

// cacheKey 快取 key:組織、專案、區域與讀取內容(設定一改就換 key)
func (s gcpScope) cacheKey(what ...string) string {
	return s.org + "|" + s.set.Project + "|" + s.set.Region + "|" + strings.Join(what, "|")
}

// scope 檢查成員、功能開關、設定、(ADC 時)專案允許清單,再取 token
func (r *gcpReader) scope(ctx context.Context, p *model.Principal, org string) (gcpScope, error) {
	if err := r.deps.Access.RequireViewer(p, org); err != nil {
		return gcpScope{}, err
	}
	if err := r.deps.Access.RequireFeature(org, featureGCP); err != nil {
		return gcpScope{}, err
	}
	set, err := r.deps.Settings.Load(org)
	if err != nil {
		return gcpScope{}, err
	}
	if !set.Configured() {
		return gcpScope{}, service.Fail(409, "GCP is not configured for this organization: set a project and region first")
	}
	cred, adc, err := r.tokens.resolve(ctx, org)
	if err != nil {
		return gcpScope{}, err
	}
	if err := r.checkProject(org, set.Project, adc); err != nil { // 允許清單可能在設定存好之後才改
		return gcpScope{}, err
	}
	tok, err := r.tokens.accessFor(ctx, cred, adc)
	if err != nil {
		return gcpScope{}, err
	}
	return gcpScope{org: org, set: set, token: tok}, nil
}

// tracked service、job 名稱要合格,而且(設定了清單時)在清單裡
func gcpTracked(what, name string, list []string) error {
	if !gcpNameRe.MatchString(name) {
		return service.Fail(400, "%s is required and must be a valid Cloud Run name", what)
	}
	if len(list) > 0 && !gcpContains(list, name) {
		return service.Fail(403, "%s %q is not tracked by this organization's GCP settings", what, name)
	}
	return nil
}

// ---- 上游請求與錯誤 ----

// call 送請求,回 JSON(已解開)。錯誤都是可對外的(不含 token、上游內容只留整理過的簡短說明)
func (r *gcpReader) call(ctx context.Context, tok, method, u string, body any) (any, error) {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, service.Fail(500, "could not build the Google API request")
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := egress.Fetch(r.deps.Doer, req)
	if err != nil {
		return nil, err
	}
	if !resp.OK() {
		return nil, gcpStatusError(resp, r.deps.now())
	}
	var out any
	if json.Unmarshal(resp.Body, &out) != nil {
		return nil, service.Fail(502, "Google API returned an unexpected response")
	}
	return out, nil
}

// gcpStatusError 上游非 2xx 的說明(同 console 的 GCPExplain,英文;不帶上游內容,只帶整理過的 error.message)
func gcpStatusError(r *egress.Response, now time.Time) error {
	if gcpIsQuota(r) {
		return &gcpRateLimit{err: errGCPRateLimited, Wait: egress.ParseRateLimit(r.Status, r.Header, now).Wait(now)}
	}
	detail := gcpUpstreamMessage(r.Body)
	switch r.Status {
	case http.StatusUnauthorized:
		return service.Fail(502, "Google rejected the server's access token; check the service account key or the Cloud Run identity")
	case http.StatusForbidden:
		return service.Fail(502, "permission denied: the identity needs the Viewer role (roles/viewer) on the project, and the Cloud Run, Logging and Monitoring APIs must be enabled%s", detail)
	case http.StatusNotFound:
		return service.Fail(404, "not found: check the project id, region and name%s", detail)
	}
	return service.Fail(502, "Google API returned HTTP %d; retry later", r.Status)
}

type gcpErrBody struct {
	Error struct {
		Message string `json:"message"`
		Status  string `json:"status"`
		Errors  []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
		Details []struct {
			Reason string `json:"reason"`
		} `json:"details"`
	} `json:"error"`
}

// gcpIsQuota 429,或 403 但原因是配額、限流(Google 常用 403 表示)
func gcpIsQuota(r *egress.Response) bool {
	if r.Status == http.StatusTooManyRequests {
		return true
	}
	if r.Status != http.StatusForbidden {
		return false
	}
	var b gcpErrBody
	if json.Unmarshal(r.Body, &b) != nil {
		return false
	}
	reasons := []string{b.Error.Status}
	for _, e := range b.Error.Errors {
		reasons = append(reasons, e.Reason)
	}
	for _, d := range b.Error.Details {
		reasons = append(reasons, d.Reason)
	}
	for _, x := range reasons {
		switch x {
		case "RESOURCE_EXHAUSTED", "rateLimitExceeded", "RATE_LIMIT_EXCEEDED", "userRateLimitExceeded", "quotaExceeded", "RATE_LIMIT":
			return true
		}
	}
	return false
}

// gcpUpstreamMessage Google 的 error.message:去控制字元、遮機密、限長;沒有就空字串。回傳前面帶句點與空白,可直接接在句子後面
func gcpUpstreamMessage(body []byte) string {
	var b gcpErrBody
	if json.Unmarshal(body, &b) != nil || strings.TrimSpace(b.Error.Message) == "" {
		return ""
	}
	return " (Google says: " + redact.Cap(redact.Secrets(redact.StripControl(b.Error.Message, false)), 200) + ")"
}

// ---- 概況 ----

// Overview 服務與 Job 的狀態(60 秒快取;refresh 手動重新整理,至少間隔 10 秒)
func (r *gcpReader) Overview(ctx context.Context, p *model.Principal, org string, refresh bool) (*GCPOverview, error) {
	sc, err := r.scope(ctx, p, org)
	if err != nil {
		return nil, err
	}
	res, err := gcpFetch(r.cache, sc.cacheKey("overview", strings.Join(sc.set.Services, ","), strings.Join(sc.set.Jobs, ",")), refresh, func() (GCPSnapshot, error) { return r.fetchSnapshot(ctx, sc) })
	if err != nil {
		return nil, err
	}
	return &GCPOverview{GCPSnapshot: res.Val, Project: sc.set.Project, Region: sc.set.Region, FetchedAt: model.Time{Time: res.At},
		Stale: res.Stale, RateLimited: res.RateLimited, ConsoleURL: gcpConsoleURL(sc.set.Project, sc.set.Region, "", "")}, nil
}

func (r *gcpReader) fetchSnapshot(ctx context.Context, sc gcpScope) (GCPSnapshot, error) {
	services, err := r.listServices(ctx, sc)
	if err != nil {
		return GCPSnapshot{}, err
	}
	jobs, err := r.listJobs(ctx, sc)
	if err != nil {
		return GCPSnapshot{}, err
	}
	return GCPSnapshot{Services: services, Jobs: jobs}, nil
}

func (r *gcpReader) listServices(ctx context.Context, sc gcpScope) ([]GCPService, error) {
	obj, err := r.call(ctx, sc.token, http.MethodGet, fmt.Sprintf("%s%s/services?pageSize=%d", r.ep.Run, sc.runBase(), gcpListPage), nil)
	if err != nil {
		return nil, err
	}
	out := []GCPService{}
	for _, d := range gjMaps(gjMap(obj)["services"]) {
		if s := gcpParseService(d); len(sc.set.Services) == 0 || gcpContains(sc.set.Services, s.ID) {
			s.Message = gcpSafeText(s.Message)
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *gcpReader) listJobs(ctx context.Context, sc gcpScope) ([]GCPJob, error) {
	obj, err := r.call(ctx, sc.token, http.MethodGet, fmt.Sprintf("%s%s/jobs?pageSize=%d", r.ep.Run, sc.runBase(), gcpListPage), nil)
	if err != nil {
		return nil, err
	}
	jobs := []GCPJob{}
	for _, d := range gjMaps(gjMap(obj)["jobs"]) {
		name := gcpLastPart(gjStr(d["name"]))
		if len(sc.set.Jobs) > 0 && !gcpContains(sc.set.Jobs, name) {
			continue
		}
		j := GCPJob{ID: name, Executions: []GCPExecution{}}
		if e, ok := d["latestCreatedExecution"].(map[string]any); ok {
			x := gcpParseJobSummary(e)
			x.Message = gcpSafeText(x.Message)
			j.Latest = &x
		}
		jobs = append(jobs, j)
	}
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].ID < jobs[j].ID })
	return jobs, nil
}

// gcpScrub 來自 Google 或日誌的文字遮機密(整段 PEM 私鑰也在 redact.Secrets 裡)
func gcpScrub(s string) string { return redact.Secrets(s) }

// gcpSafeText 來自 Google 的說明文字:遮機密、限長
func gcpSafeText(s string) string { return redact.Cap(redact.Secrets(s), gcpMaxLogText) }

// ---- 版本、執行 ----

// Revisions 某個服務最近的版本
func (r *gcpReader) Revisions(ctx context.Context, p *model.Principal, org, svc string, refresh bool) ([]GCPRevision, error) {
	sc, err := r.scope(ctx, p, org)
	if err != nil {
		return nil, err
	}
	if err := gcpTracked("service", svc, sc.set.Services); err != nil {
		return nil, err
	}
	res, err := gcpFetch(r.cache, sc.cacheKey("revisions", svc), refresh, func() ([]GCPRevision, error) {
		u := fmt.Sprintf("%s%s/services/%s/revisions?pageSize=%d", r.ep.Run, sc.runBase(), url.PathEscape(svc), gcpPageSmall)
		obj, err := r.call(ctx, sc.token, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		out := []GCPRevision{}
		for _, d := range gjMaps(gjMap(obj)["revisions"]) {
			rev := gcpParseRevision(d)
			rev.Message = gcpSafeText(rev.Message)
			out = append(out, rev)
		}
		sort.SliceStable(out, func(i, j int) bool { return gcpTimeOrPast(out[i].CreatedAt).After(gcpTimeOrPast(out[j].CreatedAt)) })
		return out, nil
	})
	return res.Val, err
}

// Executions 某個 Job 最近的執行
func (r *gcpReader) Executions(ctx context.Context, p *model.Principal, org, job string, refresh bool) ([]GCPExecution, error) {
	sc, err := r.scope(ctx, p, org)
	if err != nil {
		return nil, err
	}
	if err := gcpTracked("job", job, sc.set.Jobs); err != nil {
		return nil, err
	}
	res, err := gcpFetch(r.cache, sc.cacheKey("executions", job), refresh, func() ([]GCPExecution, error) {
		u := fmt.Sprintf("%s%s/jobs/%s/executions?pageSize=%d", r.ep.Run, sc.runBase(), url.PathEscape(job), gcpPageSmall)
		obj, err := r.call(ctx, sc.token, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		out := []GCPExecution{}
		for _, d := range gjMaps(gjMap(obj)["executions"]) {
			x := gcpParseExecution(d)
			x.Message = gcpSafeText(x.Message)
			out = append(out, x)
		}
		sort.SliceStable(out, func(i, j int) bool { return gcpTimeOrPast(out[i].CreatedAt).After(gcpTimeOrPast(out[j].CreatedAt)) })
		return out, nil
	})
	return res.Val, err
}

// ---- 日誌 ----

// GCPLogQuery 日誌查詢。Service、Job 擇一(必填);其餘空值用預設
type GCPLogQuery struct {
	Service, Job string
	Severity     string // 預設 ERROR
	Hours        int    // 預設 24,最多 720
	Contains     string
	Limit        int // 預設 50,最多 500
}

// normalize 補預設、夾住範圍、檢查嚴重程度;並檢查 service 或 job 擇一
func (q GCPLogQuery) normalize() (GCPLogQuery, error) {
	q.Service, q.Job, q.Contains = strings.TrimSpace(q.Service), strings.TrimSpace(q.Job), strings.TrimSpace(q.Contains)
	if (q.Service == "") == (q.Job == "") {
		return q, service.Fail(400, "give exactly one of service or job")
	}
	q.Severity = strings.ToUpper(strings.TrimSpace(q.Severity))
	if q.Severity == "" {
		q.Severity = "ERROR"
	}
	if !gcpContains(GCPSeverities, q.Severity) {
		return q, service.Fail(400, "severity must be one of %s", strings.Join(GCPSeverities, ", "))
	}
	if len([]rune(q.Contains)) > gcpMaxContains {
		return q, service.Fail(400, "contains is too long (at most %d characters)", gcpMaxContains)
	}
	q.Hours = gcpClamp(q.Hours, gcpDefaultHours, gcpMaxHours)
	q.Limit = gcpClamp(q.Limit, gcpDefaultLogs, gcpMaxLogs)
	return q, nil
}

// gcpClamp 0(沒給)用預設,其餘夾在 1..max
func gcpClamp(v, def, maxV int) int {
	if v == 0 {
		v = def
	}
	return min(maxV, max(1, v))
}

// Logs Cloud Logging 的日誌。輸出經過 redact.Secrets(token、密碼等遮掉)、單筆限長
func (r *gcpReader) Logs(ctx context.Context, p *model.Principal, org string, q GCPLogQuery, refresh bool) ([]GCPLogEntry, error) {
	q, err := q.normalize()
	if err != nil {
		return nil, err
	}
	sc, err := r.scope(ctx, p, org)
	if err != nil {
		return nil, err
	}
	if q.Service != "" {
		err = gcpTracked("service", q.Service, sc.set.Services)
	} else {
		err = gcpTracked("job", q.Job, sc.set.Jobs)
	}
	if err != nil {
		return nil, err
	}
	key := sc.cacheKey("logs", q.Service, q.Job, q.Severity, fmt.Sprint(q.Hours), fmt.Sprint(q.Limit), q.Contains)
	res, err := gcpFetch(r.cache, key, refresh, func() ([]GCPLogEntry, error) { return r.fetchLogs(ctx, sc, q) })
	return res.Val, err
}

func (r *gcpReader) fetchLogs(ctx context.Context, sc gcpScope, q GCPLogQuery) ([]GCPLogEntry, error) {
	since := r.deps.now().Add(-time.Duration(q.Hours) * time.Hour)
	obj, err := r.call(ctx, sc.token, http.MethodPost, r.ep.Logging+"/v2/entries:list", map[string]any{
		"resourceNames": []string{"projects/" + sc.set.Project}, "orderBy": "timestamp desc", "pageSize": q.Limit,
		"filter": gcpLogFilter(q.Service, q.Job, q.Severity, since, q.Contains),
	})
	if err != nil {
		return nil, err
	}
	out := []GCPLogEntry{}
	for _, d := range gjMaps(gjMap(obj)["entries"]) {
		e := gcpParseLogEntry(d)
		e.Text, e.RequestURL = gcpSafeText(e.Text), gcpSafeText(e.RequestURL)
		out = append(out, e)
	}
	return out, nil
}

// ---- 指標 ----

// Metrics 某個服務的請求量(依回應類別)、延遲 p95、執行個體數
func (r *gcpReader) Metrics(ctx context.Context, p *model.Principal, org, svc string, hours int, refresh bool) (*GCPMetricsResult, error) {
	sc, err := r.scope(ctx, p, org)
	if err != nil {
		return nil, err
	}
	if err := gcpTracked("service", svc, sc.set.Services); err != nil {
		return nil, err
	}
	hours = gcpClamp(hours, gcpDefaultHours, gcpMaxHours)
	res, err := gcpFetch(r.cache, sc.cacheKey("metrics", svc, fmt.Sprint(hours)), refresh, func() (GCPMetrics, error) {
		return r.fetchMetrics(ctx, sc, svc, hours)
	})
	if err != nil {
		return nil, err
	}
	out := newGCPMetricsResult(res.Val)
	return &out, nil
}

// gcpSeries 一條 Monitoring 查詢:指標、對齊方式、跨序列合併、分組、點的 series 標籤與預設名稱
type gcpSeries struct{ metric, aligner, reducer, groupBy, label, fallback string }

var (
	gcpReqSeries  = gcpSeries{"run.googleapis.com/request_count", "ALIGN_DELTA", "REDUCE_SUM", "metric.labels.response_code_class", "response_code_class", "other"}
	gcpLatSeries  = gcpSeries{"run.googleapis.com/request_latencies", "ALIGN_DELTA", "REDUCE_PERCENTILE_95", "", "", "p95"}
	gcpInstSeries = gcpSeries{"run.googleapis.com/container/instance_count", "ALIGN_MAX", "REDUCE_SUM", "", "", "instances"}
)

func (r *gcpReader) fetchMetrics(ctx context.Context, sc gcpScope, svc string, hours int) (GCPMetrics, error) {
	m := GCPMetrics{Hours: hours}
	end := r.deps.now()
	query := func(s gcpSeries) ([]GCPPoint, error) {
		u := r.ep.Monitoring + "/v3/projects/" + url.PathEscape(sc.set.Project) + "/timeSeries?" +
			gcpSeriesQuery(s.metric, svc, hours, s.aligner, s.reducer, s.groupBy, end)
		obj, err := r.call(ctx, sc.token, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		return gcpPoints(obj, s.label, s.fallback), nil
	}
	var err error
	if m.Requests, err = query(gcpReqSeries); err != nil {
		return m, err
	}
	if m.LatencyP95, err = query(gcpLatSeries); err != nil {
		return m, err
	}
	m.Instances, err = query(gcpInstSeries)
	return m, err
}

package integrations

import (
	"strings"

	"omixor-core/service"
)

// GCP 的 MCP 工具:gcp、gcp_logs、gcp_metrics(名稱與參數同 console 原本的工具)。
// 輸出是讀取器的結果(GCPOverview 等,JSON 欄位同 REST 路由)。只能讀組織設定的專案與服務、Job(設了清單時)

const gcpToolRecent = 10 // gcp 附上的版本、執行最多幾筆

func gcpToolSpecs() []toolSpec {
	return []toolSpec{
		{name: "gcp", title: "GCP overview", feature: featureGCP, fn: gcpOverviewTool,
			desc: "List the status, current revision, traffic, and URL of the Cloud Run services in the GCP project configured for this organization, " +
				"plus the latest execution of each Cloud Run Job. With service, also returns its recent revisions; with job, its recent executions. " +
				"The data is cached for about a minute; refresh=true re-reads first. Read-only. An organization admin must first configure the GCP project and region in the organization's integration settings.",
			schema: schemaObj(map[string]any{
				"service": pStr("Cloud Run service name, for example my-service"),
				"job":     pStr("Cloud Run Job name, for example my-sync-job"),
				"refresh": pBool("Re-read first"),
			})},
		{name: "gcp_logs", title: "Query GCP logs", feature: featureGCP, fn: gcpLogsTool,
			desc: "Read Cloud Run service or Job logs from Cloud Logging (newest first). Give exactly one of service or job. By default only ERROR and above from the last 24 hours. Secrets in log text are masked. Read-only.",
			schema: schemaObj(map[string]any{
				"service":  pStr("Cloud Run service name (give this or job)"),
				"job":      pStr("Cloud Run Job name (give this or service)"),
				"severity": pEnum("Minimum severity, default ERROR", "DEFAULT", "INFO", "WARNING", "ERROR", "CRITICAL"),
				"hours":    pInt("Hours to look back, default 24, max 720"),
				"contains": pStr("Text the log content must contain"),
				"limit":    pInt("Number of entries, default 50, max 500"),
			})},
		{name: "gcp_metrics", title: "GCP service metrics", feature: featureGCP, fn: gcpMetricsTool,
			desc: "Read a Cloud Run service's request count (by 2xx/4xx/5xx), p95 latency, and instance count from Cloud Monitoring, with totals and time series. Read-only.",
			schema: schemaObj(map[string]any{
				"service": pStr("Cloud Run service name; may be omitted when there is only one service"),
				"hours":   pInt("Hours to look back, default 24, max 720"),
			})},
	}
}

// gcpToolOverview gcp 的輸出:概況,加上 service 的版本或 job 的執行
type gcpToolOverview struct {
	*GCPOverview
	Revisions  []GCPRevision  `json:"revisions,omitempty"`
	Executions []GCPExecution `json:"executions,omitempty"`
}

func gcpOverviewTool(r toolReq) (any, error) {
	refresh, _ := r.args.Bool("refresh")
	ov, err := r.rs.gcp.Overview(r.ctx, r.p, r.org, refresh)
	if err != nil {
		return nil, err
	}
	out := gcpToolOverview{GCPOverview: ov}
	if svc := r.args.Str("service"); svc != "" {
		revs, err := r.rs.gcp.Revisions(r.ctx, r.p, r.org, svc, refresh)
		if err != nil {
			return nil, err
		}
		out.Revisions = head(revs, gcpToolRecent)
	}
	if job := r.args.Str("job"); job != "" {
		ex, err := r.rs.gcp.Executions(r.ctx, r.p, r.org, job, refresh)
		if err != nil {
			return nil, err
		}
		out.Executions = head(ex, gcpToolRecent)
	}
	return out, nil
}

func gcpLogsTool(r toolReq) (any, error) {
	hours, _ := r.args.Int("hours")
	limit, _ := r.args.Int("limit")
	q, err := GCPLogQuery{Service: r.args.Str("service"), Job: r.args.Str("job"), Severity: r.args.Str("severity"),
		Hours: hours, Contains: r.args.Str("contains"), Limit: limit}.normalize() // 補預設,輸出才有實際用的 hours、severity
	if err != nil {
		return nil, err
	}
	logs, err := r.rs.gcp.Logs(r.ctx, r.p, r.org, q, false)
	if err != nil {
		return nil, err
	}
	return map[string]any{"count": len(logs), "hours": q.Hours, "severity": q.Severity, "entries": logs}, nil
}

// gcpToolMetrics gcp_metrics 的輸出:讀取器的結果(hours、requests、latencyP95、instances、totals)加上 service
type gcpToolMetrics struct {
	Service string `json:"service"`
	*GCPMetricsResult
}

func gcpMetricsTool(r toolReq) (any, error) {
	svc, err := r.rs.gcp.metricsService(r, r.args.Str("service"))
	if err != nil {
		return nil, err
	}
	hours, _ := r.args.Int("hours")
	m, err := r.rs.gcp.Metrics(r.ctx, r.p, r.org, svc, hours, false)
	if err != nil {
		return nil, err
	}
	return gcpToolMetrics{Service: svc, GCPMetricsResult: m}, nil
}

// metricsService 沒給 service 時:概況裡只有一個服務就用它,否則回英文提示(列出有哪些)
func (r *gcpReader) metricsService(req toolReq, svc string) (string, error) {
	if svc != "" {
		return svc, nil
	}
	ov, err := r.Overview(req.ctx, req.p, req.org, false)
	if err != nil {
		return "", err
	}
	names := make([]string, len(ov.Services))
	for i, s := range ov.Services {
		names[i] = s.ID
	}
	if len(names) != 1 {
		return "", service.Fail(400, "Give service. Available: %s", strings.Join(names, ", "))
	}
	return names[0], nil
}

package integrations

import (
	"fmt"
	"omixor-core/egress"
	"regexp"
	"sort"
	"strings"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// GCP 讀取需要的外部相依,集中在 gcpDeps(測試換成假的;module.go 用 newGCPDeps 接上真的)。

// gcpAccess 組織權限檢查(*service.Service 就是):成員可讀、組織管理員可改
type gcpAccess interface {
	RequireViewer(p *model.Principal, org string) error
	RequireOrgAdmin(p *model.Principal, org string) error
	RequireFeature(org, key string) error
}

// gcpSettingsStore 組織的 GCP 設定存放(OrgDoc kind = gcp,見 gcp_settings.go)
type gcpSettingsStore interface {
	Load(org string) (GCPSettings, error)
	// Update 在鎖裡「讀、套用、存」並寫稽核(integration.gcp.<action>,action = save 或 import);apply 回錯誤就不存。呼叫端已驗證權限。回傳存好的設定(補上署名與時間)
	Update(p *model.Principal, org, action string, apply func(cur GCPSettings) (GCPSettings, error)) (GCPSettings, error)
}

// 預設的 Google API 網址(測試換成 httptest)
const (
	gcpRunBase        = "https://run.googleapis.com"
	gcpLoggingBase    = "https://logging.googleapis.com"
	gcpMonitoringBase = "https://monitoring.googleapis.com"
	gcpTokenURL       = "https://oauth2.googleapis.com/token"
	gcpMetadataBase   = "http://metadata.google.internal" // 只有 metadataClient 用,而且是固定的主機
)

// gcpEndpoints 上游服務的網址開頭(不含尾端斜線)
type gcpEndpoints struct {
	Run, Logging, Monitoring, Token string
}

func defaultGCPEndpoints() gcpEndpoints {
	return gcpEndpoints{Run: gcpRunBase, Logging: gcpLoggingBase, Monitoring: gcpMonitoringBase, Token: gcpTokenURL}
}

// gcpDeps GCP 讀取的相依
type gcpDeps struct {
	Access gcpAccess
	// Tokens 取組織的 GCP 服務帳戶金鑰(kind = gcp);沒有金鑰時改用 ADC(Cloud Run 的執行身分)
	Tokens TokenSource
	// Doer 連 Google API 與 token 端點的 client(NewClient 建的:SSRF 防護、大小上限)
	Doer     egress.Doer
	Settings gcpSettingsStore
	// Allow 伺服器層級的專案允許清單(OMIXOR_GCP_PROJECTS):用 ADC 時組織只能選清單裡的專案
	Allow GCPAllowList
	Now   func() time.Time
	// Endpoints 空白欄位用預設
	Endpoints gcpEndpoints
	// MetadataBase 只有測試會設(預設是固定的 metadata 主機)
	MetadataBase string
}

func (d gcpDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d gcpDeps) endpoints() gcpEndpoints {
	e, def := d.Endpoints, defaultGCPEndpoints()
	for _, f := range []struct{ got, def *string }{{&e.Run, &def.Run}, {&e.Logging, &def.Logging}, {&e.Monitoring, &def.Monitoring}, {&e.Token, &def.Token}} {
		if *f.got == "" {
			*f.got = *f.def
		}
		*f.got = strings.TrimSuffix(*f.got, "/")
	}
	return e
}

// newGCPDeps 正式環境的相依:svc 提供權限、時鐘與 store;tokens 通常是 StoreSource;doer 是 NewClient 建的 client
func newGCPDeps(svc *Service, tokens TokenSource, doer egress.Doer, allow GCPAllowList) gcpDeps {
	return gcpDeps{Access: svc.Svc, Tokens: tokens, Doer: doer, Settings: gcpDocStore{svc: svc}, Allow: allow,
		Now: func() time.Time { return svc.Svc.NowTime().Time }}
}

// ---- 專案允許清單(OMIXOR_GCP_PROJECTS) ----

// GCPAllowList 組織 id → 允許 ADC 使用的專案。沒列的組織不能用 ADC
type GCPAllowList map[string][]string

var gcpProjectRe = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

// GCPValidProject Google Cloud 專案 id 的格式(6–30 字元的小寫字母、數字、連字號)
func GCPValidProject(s string) bool { return gcpProjectRe.MatchString(s) }

// ParseGCPProjects 解析 OMIXOR_GCP_PROJECTS。格式:
//
//	org1=projA,projB;org2=projC
//
// 組織與專案用 = 隔開(專案 id 不含 = 與 ;),專案之間用逗號,組織之間用分號;空白會被去掉,結尾可以多一個分號,空字串 = 沒有任何組織可用 ADC。
// 格式不對(缺 =、組織或專案空白或格式不合、同一個組織出現兩次)回錯誤,不猜;錯誤訊息不含整串設定值
func ParseGCPProjects(s string) (GCPAllowList, error) {
	out := GCPAllowList{}
	for i, entry := range strings.Split(s, ";") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		org, projects, err := parseGCPEntry(entry)
		if err != nil {
			return nil, fmt.Errorf("OMIXOR_GCP_PROJECTS 第 %d 段:%w", i+1, err)
		}
		if _, dup := out[org]; dup {
			return nil, fmt.Errorf("OMIXOR_GCP_PROJECTS 第 %d 段:組織 %q 重複出現", i+1, org)
		}
		out[org] = projects
	}
	return out, nil
}

func parseGCPEntry(entry string) (string, []string, error) {
	org, list, ok := strings.Cut(entry, "=")
	org = strings.TrimSpace(org)
	if !ok || !model.ValidOrgID(org) {
		return "", nil, fmt.Errorf("要寫成 組織=專案1,專案2(組織 id 不合格或缺少 =)")
	}
	var projects []string
	for _, p := range strings.Split(list, ",") {
		p = strings.TrimSpace(p)
		if !GCPValidProject(p) {
			return "", nil, fmt.Errorf("組織 %q 的專案 id %q 格式不合(6–30 字元的小寫字母、數字、連字號)", org, trunc(p, 40))
		}
		if !gcpContains(projects, p) {
			projects = append(projects, p)
		}
	}
	sort.Strings(projects)
	return org, projects, nil
}

// Projects 這個組織可以用 ADC 讀的專案(複本)
func (a GCPAllowList) Projects(org string) []string { return append([]string(nil), a[org]...) }

// Allows 組織可不可以用 ADC 讀這個專案
func (a GCPAllowList) Allows(org, project string) bool { return gcpContains(a[org], project) }

// errGCPProjectNotAllowed 用 ADC 但專案不在伺服器的允許清單。不洩漏清單內容(清單由維運者設定,管理員改問維運者)
func errGCPProjectNotAllowed(project string) error {
	return service.Fail(403, "project %q is not allowed for this organization; ask the server operator to add it to OMIXOR_GCP_PROJECTS, or set an organization service account key", trunc(project, 40))
}

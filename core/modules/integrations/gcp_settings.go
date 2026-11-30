package integrations

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"omixor-core/model"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 組織的 GCP 設定:專案、區域、追蹤哪些 Cloud Run 服務與 Job(OrgDoc kind = gcp,做法同 GitHub、GitLab 設定)。
//
//	讀:組織成員
//	改:組織管理員;用 ADC(伺服器的執行身分)時,專案必須在伺服器的允許清單(OMIXOR_GCP_PROJECTS);用組織自己的金鑰不受限

const maxGCPNames = 100

var (
	gcpRegionRe = regexp.MustCompile(`^[a-z]+-[a-z]+[0-9]+$`)
	// Cloud Run 服務與 Job 名稱:小寫字母開頭,小寫字母、數字、連字號,最長 63
	gcpNameRe = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

// ---- 存放(OrgDoc) ----

// gcpDocStore 用 Service 既有的 OrgDoc 讀寫(getDoc / saveDoc)與模組鎖、稽核
type gcpDocStore struct{ svc *Service }

func (d gcpDocStore) Load(org string) (GCPSettings, error) {
	var x GCPSettings
	ok, at, by, who, err := d.svc.getDoc(org, gcpDocKind, &x)
	if err != nil {
		return GCPSettings{}, err
	}
	if !ok {
		return DefaultGCPSettings(), nil
	}
	x.Services, x.Jobs = gcpNonNil(x.Services), gcpNonNil(x.Jobs)
	x.Saved, x.UpdatedAt, x.UpdatedBy, x.UpdatedByActor = true, at, by, who
	return x, nil
}

func gcpNonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func (d gcpDocStore) Update(p *model.Principal, org, action string, apply func(GCPSettings) (GCPSettings, error)) (GCPSettings, error) {
	defer d.svc.lock()()
	cur, err := d.Load(org)
	if err != nil {
		return GCPSettings{}, err
	}
	x, err := apply(cur)
	if err != nil {
		return GCPSettings{}, err
	}
	now := d.svc.Svc.NowTime()
	x.UpdatedAt, x.UpdatedBy = &now, d.svc.Svc.WhoActor(p)
	doc := x
	doc.Saved, doc.UpdatedAt, doc.UpdatedBy, doc.UpdatedByActor = false, nil, "", nil // data 只放設定本身
	if err := d.svc.saveDoc(org, gcpDocKind, doc, x.UpdatedAt, x.UpdatedBy); err != nil {
		return GCPSettings{}, err
	}
	x.Saved = true
	x.UpdatedBy, x.UpdatedByActor = d.svc.Svc.WhoPresent(x.UpdatedBy)
	d.svc.Svc.Audit(p, "integration.gcp."+action, org, map[string]any{"project": x.Project, "region": x.Region, "services": len(x.Services), "jobs": len(x.Jobs)})
	return x, nil
}

// ---- 規則 ----

// applyGCPInput 把輸入套到目前設定並檢查格式(不含允許清單,那要知道憑證種類)
func applyGCPInput(cur GCPSettings, in GCPSettingsInput) (GCPSettings, error) {
	if in.Project != nil {
		cur.Project = strings.TrimSpace(*in.Project)
		if cur.Project != "" && !GCPValidProject(cur.Project) {
			return cur, service.Fail(400, "project must be a Google Cloud project id (6-30 lowercase letters, digits or hyphens)")
		}
	}
	if in.Region != nil {
		cur.Region = strings.TrimSpace(*in.Region)
		if cur.Region == "" {
			cur.Region = GCPDefaultRegion
		}
		if !gcpRegionRe.MatchString(cur.Region) {
			return cur, service.Fail(400, "region must look like asia-east1")
		}
	}
	var err error
	if in.Services != nil {
		if cur.Services, err = cleanGCPNames(*in.Services, "service"); err != nil {
			return cur, err
		}
	}
	if in.Jobs != nil {
		if cur.Jobs, err = cleanGCPNames(*in.Jobs, "job"); err != nil {
			return cur, err
		}
	}
	return cur, nil
}

// cleanGCPNames 去空白、去重、檢查格式與數量
func cleanGCPNames(in []string, what string) ([]string, error) {
	out := []string{}
	for _, n := range in {
		n = strings.TrimSpace(n)
		switch {
		case n == "":
			continue
		case !gcpNameRe.MatchString(n):
			return nil, service.Fail(400, "invalid %s name %q (lowercase letters, digits and hyphens, starting with a letter)", what, trunc(n, 40))
		case gcpContains(out, n):
			continue
		}
		out = append(out, n)
	}
	if len(out) > maxGCPNames {
		return nil, service.Fail(400, "too many %ss (at most %d)", what, maxGCPNames)
	}
	return out, nil
}

// checkProject 用 ADC 時專案要在伺服器的允許清單;用組織金鑰不受限
func (r *gcpReader) checkProject(org, project string, adc bool) error {
	if adc && project != "" && !r.deps.Allow.Allows(org, project) {
		return errGCPProjectNotAllowed(project)
	}
	return nil
}

// ---- 讀、改 ----

// authMethod 目前用哪種憑證:adc、oauth(瀏覽器授權)、service_account。授權要重新做的時候仍回 oauth,設定照樣能改
func (r *gcpReader) authMethod(ctx context.Context, org string) (string, error) {
	c, adc, err := r.tokens.resolve(ctx, org)
	switch {
	case c.Method == orgcreds.MethodOAuth:
		return "oauth", nil
	case err != nil:
		return "unavailable", err
	case adc:
		return "adc", nil
	}
	return "service_account", nil
}

// view 設定 + 目前用哪種憑證(+ ADC 時可選的專案)。
// 組織沒有憑證、伺服器也沒開放任何專案給它用執行身分時是 "none"(畫面不能說「不需要組織憑證」)
func (r *gcpReader) view(ctx context.Context, org string, s GCPSettings) *GCPSettingsView {
	v := &GCPSettingsView{GCPSettings: s}
	v.Auth, _ = r.authMethod(ctx, org)
	if v.Auth == "adc" {
		if v.AllowedProjects = r.deps.Allow.Projects(org); len(v.AllowedProjects) == 0 {
			v.Auth = "none"
		}
	}
	return v
}

// GetSettings 組織成員讀
func (r *gcpReader) GetSettings(ctx context.Context, p *model.Principal, org string) (*GCPSettingsView, error) {
	if err := r.deps.Access.RequireViewer(p, org); err != nil {
		return nil, err
	}
	s, err := r.deps.Settings.Load(org)
	if err != nil {
		return nil, err
	}
	return r.view(ctx, org, s), nil
}

// SaveSettings 組織管理員改
func (r *gcpReader) SaveSettings(ctx context.Context, p *model.Principal, org string, in GCPSettingsInput) (*GCPSettingsView, error) {
	if err := r.deps.Access.RequireOrgAdmin(p, org); err != nil {
		return nil, err
	}
	method, err := r.authMethod(ctx, org)
	if err != nil {
		return nil, err
	}
	s, err := r.deps.Settings.Update(p, org, "save", func(cur GCPSettings) (GCPSettings, error) {
		next, err := applyGCPInput(cur, in)
		if err != nil {
			return cur, err
		}
		return next, r.checkProject(org, next.Project, method == "adc")
	})
	if err != nil {
		return nil, err
	}
	r.cache.DropOrg(org)
	return r.view(ctx, org, s), nil
}

// ---- 第一次匯入 ----

// GCPImport 第一次匯入舊裝置(console)的 GCP 設定。連線(憑證)不匯入:憑證走整合憑證的 write-only API
type GCPImport struct {
	Project  string   `json:"project"`
	Region   string   `json:"region"`
	Services []string `json:"services"`
	Jobs     []string `json:"jobs"`
}

// GCPImportResult Imported = false 表示核心已經存過,什麼都沒動;Skipped 列出格式不對或不被允許而略過的項目
type GCPImportResult struct {
	Imported bool            `json:"imported"`
	Skipped  []string        `json:"skipped"`
	Settings GCPSettingsView `json:"settings"`
}

// errGCPAlreadySaved 匯入時核心已存過:不寫入(用在 apply 裡中止儲存)
var errGCPAlreadySaved = errors.New("gcp settings already saved")

// importGCPNames 匯入用的名單清理:格式不對的略過(列在 skipped),不整份拒絕
func importGCPNames(in []string) (out, skipped []string) {
	out, skipped = []string{}, []string{}
	for _, n := range in {
		n = strings.TrimSpace(n)
		switch {
		case n == "":
		case !gcpNameRe.MatchString(n):
			skipped = append(skipped, trunc(n, 40))
		case !gcpContains(out, n) && len(out) < maxGCPNames:
			out = append(out, n)
		}
	}
	return out, skipped
}

// importGCPInput 把匯入資料整理成設定:專案格式不對或(用 ADC 時)不在允許清單就當沒設定、區域不對用預設
func (r *gcpReader) importGCPInput(org string, in GCPImport, adc bool) (GCPSettings, []string) {
	s := DefaultGCPSettings()
	var skipped []string
	if p := strings.TrimSpace(in.Project); p != "" {
		if GCPValidProject(p) && r.checkProject(org, p, adc) == nil {
			s.Project = p
		} else {
			skipped = append(skipped, trunc(p, 40))
		}
	}
	if g := strings.TrimSpace(in.Region); g != "" {
		if gcpRegionRe.MatchString(g) {
			s.Region = g
		} else {
			skipped = append(skipped, trunc(g, 40))
		}
	}
	var sk []string
	s.Services, sk = importGCPNames(in.Services)
	skipped = append(skipped, sk...)
	s.Jobs, sk = importGCPNames(in.Jobs)
	return s, append(skipped, sk...)
}

// ImportSettings 第一次搬資料用(組織管理員):核心還沒存過才寫入(同 ImportGitHubSettings)
func (r *gcpReader) ImportSettings(ctx context.Context, p *model.Principal, org string, in GCPImport) (*GCPImportResult, error) {
	if err := r.deps.Access.RequireOrgAdmin(p, org); err != nil {
		return nil, err
	}
	method, err := r.authMethod(ctx, org)
	if err != nil {
		return nil, err
	}
	next, skipped := r.importGCPInput(org, in, method == "adc")
	if skipped == nil {
		skipped = []string{}
	}
	saved, err := r.deps.Settings.Update(p, org, "import", func(cur GCPSettings) (GCPSettings, error) {
		if cur.Saved {
			return cur, errGCPAlreadySaved
		}
		return next, nil
	})
	imported := err == nil
	if errors.Is(err, errGCPAlreadySaved) {
		saved, err = r.deps.Settings.Load(org)
	}
	if err != nil {
		return nil, err
	}
	if imported {
		r.cache.DropOrg(org)
	}
	return &GCPImportResult{Imported: imported, Skipped: skipped, Settings: *r.view(ctx, org, saved)}, nil
}

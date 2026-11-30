package integrations

import (
	"context"
	"net/http"
	"net/url"
	"omixor-core/egress"
	"omixor-core/snapcache"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"omixor-core/model"
	"omixor-core/service"
)

// gitlabReader 組織的 GitLab 唯讀查詢。
//
// 權限:組織成員、人類身分(角色憑證不行);只能讀組織追蹤清單裡的專案,其他一律 403。
// 憑證:TokenSource(kind = gitlab);網址是組織設定,必須 https,SSRF 由 egress 的撥號檢查把關。
// 快取:只有概況(overview)快取在記憶體(60 秒、同 key 的並行請求合併成一次);手動重新整理每個組織至少隔 10 秒;
// GitLab 限流時回舊資料並標 rateLimited。沒有背景輪詢,沒人看就不會打 GitLab。
type gitlabReader struct {
	deps gitlabDeps

	clientOnce sync.Once
	client     *http.Client
	clientErr  error

	flight singleflight.Group

	cache   *snapcache.Cache[GLOverview] // key:組織|憑證指紋|網址;sig:讀的時候追蹤的專案清單(清單變了這份就不能用)
	lastTry *snapcache.Gate              // 組織 → 上次向 GitLab 讀的時間(重新整理節流)
}

const (
	glMaxWait      = 10 * time.Minute
	glFetchTimeout = 2 * time.Minute
	glTraceDefault = 120
	glTraceMin     = 10
	glTraceMax     = 500
)

func newGitLabReader(deps gitlabDeps) *gitlabReader {
	return &gitlabReader{deps: deps, cache: snapcache.New[GLOverview](deps.now, cacheEvictAfter), lastTry: snapcache.NewGate()}
}

// ---- 權限、設定、連線 ----

// glScope 通過檢查的一次查詢:連線、設定與組織
type glScope struct {
	*glSession
	org      string
	settings GitLabSettings
}

func (g *gitlabReader) httpClient() (*http.Client, error) {
	g.clientOnce.Do(func() { g.client, g.clientErr = g.deps.newClient() })
	return g.client, g.clientErr
}

// open 檢查權限、讀設定與憑證、建連線
func (g *gitlabReader) open(ctx context.Context, p *model.Principal, org string) (*glScope, error) {
	if err := g.deps.Access(p, org); err != nil {
		return nil, err
	}
	if p.Agent != nil {
		return nil, service.Fail(403, "agent credentials cannot read GitLab data; use a user token")
	}
	st, err := g.deps.Settings(org)
	if err != nil {
		return nil, err
	}
	base, err := glBaseURL(st.BaseURL)
	if err != nil {
		return nil, err
	}
	cred, err := g.deps.Tokens.Token(ctx, org, CredGitLab)
	if err != nil {
		return nil, err
	}
	c, err := g.httpClient()
	if err != nil {
		return nil, egress.PublicError(err)
	}
	return &glScope{org: org, settings: st, glSession: &glSession{client: c, base: base, root: strings.TrimSuffix(base.String(), "/"),
		token: cred.Secret, now: g.deps.now}}, nil
}

func glBaseURL(raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, service.Fail(400, "the GitLab base URL is not configured for this organization")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, service.Fail(400, "the GitLab base URL must be an https URL")
	}
	return u, nil
}

// project 要讀的專案:寫法正規化後必須在組織追蹤的清單裡(回清單裡的寫法),否則 403
func (s *glScope) project(raw string) (string, error) {
	key, ok := NormalizeGitLabProject(raw, s.settings.BaseURL)
	if !ok {
		return "", service.Fail(400, "project must be group/project (subgroups allowed) or a numeric project id")
	}
	if t, ok := pickTracked(s.settings.Projects, key); ok {
		return t, nil
	}
	return "", service.Fail(403, "this project is not tracked by the organization")
}

// ---- 概況(快取) ----

func (s *glScope) cacheKey() string {
	return s.org + "|" + egress.Fingerprint(s.token) + "|" + s.root
}

func (s *glScope) projectsSig() string { return strings.Join(s.settings.Projects, "\n") }

// Overview 組織追蹤的專案的概況。refresh = 想重新讀(每個組織至少隔 10 秒才會真的讀,否則回快取)
func (g *gitlabReader) Overview(ctx context.Context, p *model.Principal, org string, refresh bool) (GLOverview, error) {
	s, err := g.open(ctx, p, org)
	if err != nil {
		return GLOverview{}, err
	}
	key := s.cacheKey()
	if ov, ok := g.cached(s, key, refresh); ok {
		return ov, nil
	}
	v, err, _ := g.flight.Do(key, func() (any, error) {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), glFetchTimeout)
		defer cancel()
		return g.reload(c, s, key)
	})
	if err != nil {
		return GLOverview{}, err
	}
	return v.(GLOverview), nil
}

// cached 可以直接回快取的情況:限流中、剛讀過(節流)、還新鮮且不是要重新整理
func (g *gitlabReader) cached(s *glScope, key string, refresh bool) (GLOverview, bool) {
	e, ok := g.cache.Get(key, s.projectsSig())
	if !ok {
		return GLOverview{}, false
	}
	now := g.deps.now()
	switch {
	case e.BackingOff(now):
		return glStale(e.Val, e.Until.Sub(now)), true
	case g.lastTry.Recent(s.org, now):
	case now.Sub(e.At) < snapcache.SnapshotTTL && !refresh:
	default:
		return GLOverview{}, false
	}
	ov := e.Val
	ov.Cached = true
	return ov, true
}

func glStale(ov GLOverview, wait time.Duration) GLOverview {
	ov.Cached, ov.RateLimited = true, true
	ov.RetryAfterSeconds = int((wait + time.Second - 1) / time.Second)
	return ov
}

// reload 向 GitLab 讀並更新快取;被限流時回舊資料(沒有舊資料就回錯誤)
func (g *gitlabReader) reload(ctx context.Context, s *glScope, key string) (GLOverview, error) {
	g.lastTry.Mark(s.org, g.deps.now())
	d, err := s.overview(ctx, s.settings.Projects)
	if se, ok := glStatusOf(err); ok && se.Status == http.StatusTooManyRequests {
		return g.serveStale(key, s, se.Wait, err)
	}
	if err != nil {
		return GLOverview{}, err
	}
	now := g.deps.now()
	at := model.Time{Time: now.UTC().Truncate(time.Second)}
	ov := GLOverview{Projects: d.projects, MRs: d.mrs, Pipelines: d.pipelines, Errors: d.errors, FetchedAt: &at}
	g.cache.Put(key, ov, now, s.projectsSig())
	return ov, nil
}

// serveStale 限流:記下限流到什麼時候,回舊資料;沒有舊資料就把限流錯誤丟回去
func (g *gitlabReader) serveStale(key string, s *glScope, wait time.Duration, cause error) (GLOverview, error) {
	wait = snapcache.ClampWait(wait, glMaxWait)
	e, ok := g.cache.Backoff(key, s.projectsSig(), g.deps.now(), wait, false)
	if !ok {
		return GLOverview{}, cause
	}
	return glStale(e.Val, wait), nil
}

// ---- 其他查詢(不快取) ----

// Jobs 一個 pipeline 的 jobs
func (g *gitlabReader) Jobs(ctx context.Context, p *model.Principal, org, project string, pipeline int) (GLJobList, error) {
	s, key, err := g.openProject(ctx, p, org, project)
	if err != nil {
		return GLJobList{}, err
	}
	return s.jobs(ctx, key, pipeline)
}

// JobLog job 紀錄的最後 lines 行(預設 120,範圍 10–500;去掉顏色碼,token 與像機密的片段遮蔽)
func (g *gitlabReader) JobLog(ctx context.Context, p *model.Principal, org, project string, job, lines int) (GLJobLog, error) {
	s, key, err := g.openProject(ctx, p, org, project)
	if err != nil {
		return GLJobLog{}, err
	}
	tail, err := s.traceTail(ctx, key, job, glTraceLines(lines))
	if err != nil {
		return GLJobLog{}, err
	}
	return GLJobLog{Tail: maskLog(tail, s.token)}, nil
}

func glTraceLines(n int) int { return clampOr(n, glTraceDefault, glTraceMin, glTraceMax) }

// MR 一個 MR 的說明、核准與變更的檔案
func (g *gitlabReader) MR(ctx context.Context, p *model.Principal, org, project string, iid int) (GLMRDetail, error) {
	s, key, err := g.openProject(ctx, p, org, project)
	if err != nil {
		return GLMRDetail{}, err
	}
	return s.mrDetail(ctx, key, iid)
}

func (g *gitlabReader) openProject(ctx context.Context, p *model.Principal, org, project string) (*glScope, string, error) {
	s, err := g.open(ctx, p, org)
	if err != nil {
		return nil, "", err
	}
	key, err := s.project(project)
	return s, key, err
}

package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 讀取:權限、允許清單、快取、限流、日誌遮蔽、機密不外洩

const (
	svcPath  = "/v2/projects/proj-one/locations/asia-east1/services"
	jobsPath = "/v2/projects/proj-one/locations/asia-east1/jobs"
)

func TestGCPAuthzMemberNonMemberAdmin(t *testing.T) {
	e := newGCPEnv(t)
	e.configure("o1", "proj-one", nil, nil)
	ctx := context.Background()
	if _, err := e.r.Overview(ctx, e.alice, "o1", false); err != nil {
		t.Fatalf("成員可以讀:%v", err)
	}
	if _, err := e.r.Overview(ctx, e.mallory, "o1", false); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatalf("非成員 403:%v", err)
	}
	if _, err := e.r.Overview(ctx, e.carol, "o1", false); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatalf("別的組織的管理員 403:%v", err)
	}
	if _, err := e.r.GetSettings(ctx, e.mallory, "o1"); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatalf("非成員讀設定 403:%v", err)
	}
	p := "proj-one"
	if _, err := e.r.SaveSettings(ctx, e.alice, "o1", GCPSettingsInput{Project: &p}); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatalf("成員不能改設定:%v", err)
	}
	if _, err := e.r.SaveSettings(ctx, e.boss, "o1", GCPSettingsInput{Project: &p}); err != nil {
		t.Fatalf("管理員可以改:%v", err)
	}
	if hits := e.g.hit("/computeMetadata/v1/instance/service-accounts/default/token"); hits != 1 {
		t.Fatalf("被拒的請求不該去要 token:%d", hits)
	}
}

func TestGCPNotConfigured(t *testing.T) {
	e := newGCPEnv(t)
	_, err := e.r.Overview(context.Background(), e.alice, "o1", false)
	if se := asServiceError(err); se == nil || se.Code != 409 {
		t.Fatalf("還沒設定專案:%v", err)
	}
	if e.g.hit(svcPath) != 0 {
		t.Fatal("沒設定不打上游")
	}
}

func TestGCPAllowListForADC(t *testing.T) {
	e := newGCPEnv(t)
	ctx := context.Background()
	save := func(p *GCPSettingsInput, org string) error {
		pr := e.boss
		if org == "o2" {
			pr = e.carol
		}
		_, err := e.r.SaveSettings(ctx, pr, org, *p)
		return err
	}
	str := func(s string) *string { return &s }
	// ADC(o1):不在清單 403(格式不合 400);在清單可以
	if err := save(&GCPSettingsInput{Project: str("proj-other")}, "o1"); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatalf("不在清單:%v", err)
	}
	if err := save(&GCPSettingsInput{Project: str("Not A Project")}, "o1"); asServiceError(err) == nil || asServiceError(err).Code != 400 {
		t.Fatalf("格式不合:%v", err)
	}
	if got, _ := e.set.Load("o1"); got.Project != "" {
		t.Fatal("被拒的設定不能存進去")
	}
	if err := save(&GCPSettingsInput{Project: str("proj-one")}, "o1"); err != nil {
		t.Fatal(err)
	}
	// 沒有列在清單的組織不能用 ADC;清單之後被收緊,讀取也要擋(設定存了之後才改清單)
	e.deps.Allow = GCPAllowList{}
	e.r = newGCPReader(e.deps)
	if _, err := e.r.Overview(ctx, e.alice, "o1", false); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatalf("清單收緊後讀取要 403:%v", err)
	}
	if e.g.hit(svcPath) != 0 {
		t.Fatal("被擋的專案不能打上游")
	}
	// 組織自己的金鑰(o2):清單不適用,任何專案都能設定與讀
	if err := save(&GCPSettingsInput{Project: str("any-project-xyz")}, "o2"); err != nil {
		t.Fatalf("金鑰不受清單限制:%v", err)
	}
	e.deps.Access = fakeAccess{members: map[string][]string{"alice": {"o2"}}, admins: map[string][]string{"carol": {"o2"}}}
	e.r = newGCPReader(e.deps)
	e.g.set("/v2/projects/any-project-xyz/locations/asia-east1/services", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+saToken {
			t.Errorf("要用金鑰換來的 token:%s", r.Header.Get("Authorization"))
		}
		e.g.reply(w, 200, `{"services":[]}`)
	})
	if _, err := e.r.Overview(ctx, e.alice, "o2", false); err != nil {
		t.Fatal(err)
	}
}

func TestGCPSettingsViewAndValidation(t *testing.T) {
	e := newGCPEnv(t)
	ctx := context.Background()
	v, err := e.r.GetSettings(ctx, e.alice, "o1")
	if err != nil || v.Auth != "adc" || len(v.AllowedProjects) != 1 || v.AllowedProjects[0] != "proj-one" || v.Region != "asia-east1" || v.Saved {
		t.Fatalf("%+v %v", v, err)
	}
	e.deps.Access = fakeAccess{members: map[string][]string{"alice": {"o2"}}, admins: map[string][]string{"carol": {"o2"}}}
	e.r = newGCPReader(e.deps)
	if v, _ := e.r.GetSettings(ctx, e.alice, "o2"); v.Auth != "service_account" || v.AllowedProjects != nil {
		t.Fatalf("金鑰:%+v", v)
	}
	// 輸入檢查:區域、名稱、數量;沒給的欄位不動
	s1, s2 := []string{"api", " api ", "web", ""}, []string{"Bad Name"}
	region := "asia-east1"
	proj := "proj-one"
	if _, err := e.r.SaveSettings(ctx, e.carol, "o2", GCPSettingsInput{Project: &proj, Services: &s1, Region: &region}); err != nil {
		t.Fatal(err)
	}
	got, _ := e.set.Load("o2")
	if len(got.Services) != 2 || got.Services[0] != "api" || got.Services[1] != "web" || got.Project != "proj-one" {
		t.Fatalf("去空白、去重:%+v", got)
	}
	bad := "asia east"
	for _, in := range []GCPSettingsInput{{Jobs: &s2}, {Region: &bad}, {Services: &[]string{strings.Repeat("a", 64)}}} {
		if _, err := e.r.SaveSettings(ctx, e.carol, "o2", in); asServiceError(err) == nil || asServiceError(err).Code != 400 {
			t.Errorf("%+v 應該 400:%v", in, err)
		}
	}
	if got2, _ := e.set.Load("o2"); got2.Project != "proj-one" || len(got2.Services) != 2 {
		t.Fatal("沒給的欄位要保持原樣", got2)
	}
	empty := ""
	if _, err := e.r.SaveSettings(ctx, e.carol, "o2", GCPSettingsInput{Region: &empty}); err != nil {
		t.Fatal(err)
	}
	if got3, _ := e.set.Load("o2"); got3.Region != GCPDefaultRegion {
		t.Fatal("區域清空用預設", got3)
	}
}

func TestGCPOverviewFiltersAndFormat(t *testing.T) {
	e := newGCPEnv(t)
	e.configure("o1", "proj-one", []string{"api"}, []string{"nightly"})
	ov, err := e.r.Overview(context.Background(), e.alice, "o1", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Services) != 1 || ov.Services[0].ID != "api" || len(ov.Jobs) != 1 || ov.Jobs[0].ID != "nightly" || ov.Jobs[0].Latest == nil || ov.Jobs[0].Latest.Status != "failed" {
		t.Fatalf("只給設定好的服務與 Job:%+v", ov)
	}
	if ov.Project != "proj-one" || ov.Stale || ov.RateLimited || !ov.FetchedAt.Equal(e.clock.Now()) || !strings.Contains(ov.ConsoleURL, "project=proj-one") {
		t.Fatalf("%+v", ov)
	}
	e.configure("o1", "proj-one", nil, nil)
	if all, _ := e.r.Overview(context.Background(), e.alice, "o1", false); len(all.Services) != 2 || len(all.Jobs) != 2 {
		t.Fatalf("清單空 = 全部(設定一改快取換 key 不會拿到舊的):%+v", all)
	}
}

func TestGCPCacheTTLAndRefreshThrottle(t *testing.T) {
	e := newGCPEnv(t)
	e.configure("o1", "proj-one", nil, nil)
	ctx := context.Background()
	get := func(refresh bool) { t.Helper(); mustOverview(t, e, refresh) }
	get(false)
	e.clock.Advance(30 * time.Second)
	get(false)
	if e.g.hit(svcPath) != 1 {
		t.Fatalf("60 秒內共用快取:%d", e.g.hit(svcPath))
	}
	get(true) // 距上次才 30 秒:重新整理有效(>= 10 秒)
	if e.g.hit(svcPath) != 2 {
		t.Fatalf("超過 10 秒的重新整理要重打:%d", e.g.hit(svcPath))
	}
	e.clock.Advance(5 * time.Second)
	get(true)
	if e.g.hit(svcPath) != 2 {
		t.Fatalf("10 秒內的重新整理要節流:%d", e.g.hit(svcPath))
	}
	e.clock.Advance(59 * time.Second)
	get(false)
	if e.g.hit(svcPath) != 3 {
		t.Fatalf("過了 60 秒要重打:%d", e.g.hit(svcPath))
	}
	// 設定改了:這個組織的快取作廢
	p := "proj-one"
	if _, err := e.r.SaveSettings(ctx, e.boss, "o1", GCPSettingsInput{Project: &p}); err != nil {
		t.Fatal(err)
	}
	get(false)
	if e.g.hit(svcPath) != 4 {
		t.Fatalf("改設定後重打:%d", e.g.hit(svcPath))
	}
}

func mustOverview(t *testing.T, e *gcpEnv, refresh bool) *GCPOverview {
	t.Helper()
	ov, err := e.r.Overview(context.Background(), e.alice, "o1", refresh)
	if err != nil {
		t.Fatal(err)
	}
	return ov
}

func TestGCPSingleflight(t *testing.T) {
	e := newGCPEnv(t)
	e.configure("o1", "proj-one", nil, nil)
	e.g.gate = make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.r.Overview(context.Background(), e.alice, "o1", false); err != nil {
				t.Error(err)
			}
		}()
	}
	deadline := time.Now().Add(3 * time.Second)
	for e.g.hit(svcPath) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // 讓其他請求都卡在 singleflight 上
	close(e.g.gate)
	wg.Wait()
	if n := e.g.hit(svcPath); n != 1 {
		t.Fatalf("同時 8 個請求只該打一次上游:%d", n)
	}
}

func TestGCPRateLimitServesStale(t *testing.T) {
	for name, body := range map[string]struct {
		status int
		body   string
	}{
		"429":       {429, `{"error":{"status":"RESOURCE_EXHAUSTED"}}`},
		"403 quota": {403, `{"error":{"status":"RESOURCE_EXHAUSTED","message":"Quota exceeded"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			e := newGCPEnv(t)
			e.configure("o1", "proj-one", nil, nil)
			first := mustOverview(t, e, false)
			e.g.set(svcPath, func(w http.ResponseWriter, r *http.Request) { e.g.reply(w, body.status, body.body) })
			e.clock.Advance(2 * time.Minute)
			ov := mustOverview(t, e, false)
			if !ov.Stale || !ov.RateLimited || len(ov.Services) != len(first.Services) || !ov.FetchedAt.Equal(first.FetchedAt.Time) {
				t.Fatalf("限流時給舊資料並標 rateLimited:%+v", ov)
			}
			if n := e.g.hit(svcPath); n != 2 {
				t.Fatalf("%d", n)
			}
			e.clock.Advance(10 * time.Second)
			if ov = mustOverview(t, e, true); !ov.RateLimited || e.g.hit(svcPath) != 2 {
				t.Fatalf("退避中不再打上游:%d", e.g.hit(svcPath))
			}
			e.g.set(svcPath, nil) // 恢復
			delete(e.g.override, svcPath)
			e.clock.Advance(2 * time.Minute)
			if ov = mustOverview(t, e, false); ov.Stale || ov.RateLimited {
				t.Fatalf("退避結束後恢復正常:%+v", ov)
			}
		})
	}
}

func TestGCPRateLimitWithoutCacheIs429(t *testing.T) {
	e := newGCPEnv(t)
	e.configure("o1", "proj-one", nil, nil)
	e.g.set(svcPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		e.g.reply(w, 429, `{}`)
	})
	for i := 0; i < 3; i++ {
		_, err := e.r.Overview(context.Background(), e.alice, "o1", false)
		if se := asServiceError(err); se == nil || se.Code != 429 {
			t.Fatalf("沒有舊資料回 429:%v", err)
		}
	}
	if n := e.g.hit(svcPath); n != 1 {
		t.Fatalf("429 之後要退避,不能每次都打:%d", n)
	}
	e.clock.Advance(121 * time.Second)
	e.r.Overview(context.Background(), e.alice, "o1", false)
	if n := e.g.hit(svcPath); n != 2 {
		t.Fatalf("Retry-After 過後再試:%d", n)
	}
}

func TestGCPRevisionsExecutionsAndTracking(t *testing.T) {
	e := newGCPEnv(t)
	e.configure("o1", "proj-one", []string{"api"}, []string{"nightly"})
	ctx := context.Background()
	revs, err := e.r.Revisions(ctx, e.alice, "o1", "api", false)
	if err != nil || len(revs) != 2 || revs[0].ID != "api-00002" || !revs[0].Ready || revs[0].ImageTag != "v2" {
		t.Fatalf("新的在前:%+v %v", revs, err)
	}
	ex, err := e.r.Executions(ctx, e.alice, "o1", "nightly", false)
	if err != nil || len(ex) != 2 || ex[0].ID != "new" || ex[0].Status != "failed" || ex[0].Message != "boom" || ex[0].DurationSeconds == nil || *ex[0].DurationSeconds != 60 || ex[1].Status != "succeeded" {
		t.Fatalf("%+v %v", ex, err)
	}
	// 只能讀設定好的服務與 Job
	for _, c := range []struct {
		name string
		f    func() error
		code int
	}{
		{"沒追蹤的服務", func() error { _, err := e.r.Revisions(ctx, e.alice, "o1", "web", false); return err }, 403},
		{"沒追蹤的 job", func() error { _, err := e.r.Executions(ctx, e.alice, "o1", "other", false); return err }, 403},
		{"服務名稱不合格(路徑注入)", func() error { _, err := e.r.Revisions(ctx, e.alice, "o1", "../x", false); return err }, 400},
		{"服務空白", func() error { _, err := e.r.Revisions(ctx, e.alice, "o1", "", false); return err }, 400},
		{"metrics 沒追蹤", func() error { _, err := e.r.Metrics(ctx, e.alice, "o1", "web", 24, false); return err }, 403},
		{"logs 沒追蹤", func() error { _, err := e.r.Logs(ctx, e.alice, "o1", GCPLogQuery{Service: "web"}, false); return err }, 403},
		{"logs job 沒追蹤", func() error { _, err := e.r.Logs(ctx, e.alice, "o1", GCPLogQuery{Job: "other"}, false); return err }, 403},
	} {
		if se := asServiceError(c.f()); se == nil || se.Code != c.code {
			t.Errorf("%s:應該 %d", c.name, c.code)
		}
	}
	if e.g.hit("/v2/entries:list") != 0 {
		t.Fatal("被擋的請求不能打上游")
	}
}

func TestGCPMetrics(t *testing.T) {
	e := newGCPEnv(t)
	e.configure("o1", "proj-one", nil, nil)
	m, err := e.r.Metrics(context.Background(), e.alice, "o1", "api", 99999, false)
	if err != nil || m.Hours != 720 || m.Totals.Requests != 100 || m.Totals.Req5xx != 10 || m.Totals.ErrorRate5xx != 0.1 {
		t.Fatalf("%+v %v", m, err)
	}
	if n := e.g.hit("/v3/projects/proj-one/timeSeries"); n != 3 {
		t.Fatalf("請求量、延遲、執行個體各一次:%d", n)
	}
}

func TestGCPLogsRedactionAndLimits(t *testing.T) {
	e := newGCPEnv(t)
	e.configure("o1", "proj-one", nil, nil)
	e.g.set("/v2/entries:list", func(w http.ResponseWriter, r *http.Request) {
		e.g.reply(w, 200, `{"entries":[
		 {"insertId":"1","severity":"ERROR","timestamp":"2026-05-01T11:00:00Z","textPayload":"failed Authorization: Bearer ya29.LEAKEDLEAKEDLEAKED password=hunter2 token=abc123abc123","resource":{"labels":{"service_name":"api"}}},
		 {"insertId":"2","jsonPayload":{"message":"db postgres://u:pw123@host/db down"},"httpRequest":{"requestUrl":"https://x/cb?access_token=SECRETSECRET1&a=1","status":500}},
		 {"insertId":"3","textPayload":"`+strings.Repeat("long ", 2000)+`"}]}`)
	})
	logs, err := e.r.Logs(context.Background(), e.alice, "o1", GCPLogQuery{Service: "api", Limit: 99999, Hours: 99999, Contains: `a"b`}, false)
	if err != nil || len(logs) != 3 {
		t.Fatal(err, logs)
	}
	out, _ := json.Marshal(logs)
	for _, leak := range []string{"LEAKEDLEAKED", "hunter2", "abc123abc123", "pw123", "SECRETSECRET1"} {
		if strings.Contains(string(out), leak) {
			t.Errorf("日誌外洩 %s:%s", leak, out)
		}
	}
	if !strings.Contains(string(out), "[masked]") || len([]rune(logs[2].Text)) > gcpMaxLogText {
		t.Fatal("要遮蔽並限長", len(logs[2].Text))
	}
	var req struct {
		Filter        string   `json:"filter"`
		PageSize      int      `json:"pageSize"`
		ResourceNames []string `json:"resourceNames"`
		OrderBy       string   `json:"orderBy"`
	}
	bodies := e.g.body("/v2/entries:list")
	if len(bodies) != 1 || json.Unmarshal([]byte(bodies[0]), &req) != nil {
		t.Fatal(bodies)
	}
	if req.PageSize != 500 || req.ResourceNames[0] != "projects/proj-one" || req.OrderBy != "timestamp desc" ||
		!strings.Contains(req.Filter, `severity>=ERROR`) || !strings.Contains(req.Filter, `"a\"b"`) || !strings.Contains(req.Filter, `service_name="api"`) {
		t.Fatalf("%+v", req)
	}
	ctx := context.Background()
	for _, q := range []GCPLogQuery{{}, {Service: "api", Job: "nightly"}, {Service: "api", Severity: "LOUD"}} {
		if _, err := e.r.Logs(ctx, e.alice, "o1", q, false); asServiceError(err) == nil || asServiceError(err).Code != 400 {
			t.Errorf("%+v 應該 400:%v", q, err)
		}
	}
	if _, err := e.r.Logs(ctx, e.mallory, "o1", GCPLogQuery{Service: "api"}, false); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatal("非成員", err)
	}
}

// token、金鑰、組裝出的 JWT 不能出現在任何回應、錯誤或 log
func TestGCPSecretsNeverLeak(t *testing.T) {
	var logBuf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	e := newGCPEnv(t)
	saJSON := gcpTestSAJSON(t, "")
	e.deps.Tokens = fakeTokens{"o1": saJSON}
	e.r = newGCPReader(e.deps)
	e.configure("o1", "proj-one", nil, nil)
	var assertion string
	e.g.set("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		assertion = r.PostForm.Get("assertion")
		e.g.reply(w, 200, `{"access_token":"`+saToken+`","expires_in":3600}`)
	})
	// 上游錯誤回應回顯了 Authorization 與私鑰
	echo := func(w http.ResponseWriter, r *http.Request) {
		e.g.reply(w, 403, `{"error":{"message":"denied for `+r.Header.Get("Authorization")+` key -----BEGIN PRIVATE KEY----- MIIEvQIBADANBgkqhkiG9w0BAQEFAASC -----END PRIVATE KEY-----"}}`)
	}
	e.g.set("/v2/entries:list", echo)
	e.g.set("/v3/projects/proj-one/timeSeries", echo)

	var seen []string
	collect := func(v any, err error) {
		b, _ := json.Marshal(v)
		seen = append(seen, string(b))
		if err != nil {
			seen = append(seen, err.Error())
		}
	}
	ctx := context.Background()
	collect(e.r.Overview(ctx, e.alice, "o1", false))
	collect(e.r.Logs(ctx, e.alice, "o1", GCPLogQuery{Service: "api"}, false))
	collect(e.r.Metrics(ctx, e.alice, "o1", "api", 24, false))
	collect(e.r.GetSettings(ctx, e.alice, "o1"))
	// 上游整個壞掉、連不上
	e.deps.Endpoints.Run = "http://127.0.0.1:1"
	collect(newGCPReader(e.deps).Overview(ctx, e.alice, "o1", false))

	all := strings.Join(seen, "\n") + logBuf.String()
	var sa struct {
		PrivateKey string `json:"private_key"`
	}
	json.Unmarshal([]byte(saJSON), &sa)
	body := strings.Split(strings.Split(sa.PrivateKey, "\n")[1], " ")[0]
	for name, secret := range map[string]string{"SA token": saToken, "JWT assertion": assertion, "私鑰": body, "金鑰檔原文": saJSON, "echo 私鑰": "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC"} {
		if secret == "" || strings.Contains(all, secret) {
			t.Errorf("%s 外洩(或沒取到):%s", name, all)
		}
	}
	if !strings.Contains(all, "permission denied") {
		t.Fatal("測試沒走到錯誤路徑:", all)
	}
}

// 路由:經過 module.API 外殼,驗證 URL、方法、身分與回應格式
func TestGCPRoutes(t *testing.T) {
	e := newGCPEnv(t)
	mux := http.NewServeMux()
	gcpRoutes(e.r)(mux, gcpTestKit())
	srv := httptest.NewServer(mux)
	defer srv.Close()
	do := func(user, method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/api/orgs/o1/integrations/gcp/"+path, strings.NewReader(body))
		if user != "" {
			req.Header.Set("X-User", user)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if c, _ := do("", "GET", "settings", ""); c != 401 {
		t.Fatalf("沒登入:%d", c)
	}
	if c, _ := do("mallory", "GET", "settings", ""); c != 403 {
		t.Fatalf("非成員:%d", c)
	}
	if c, b := do("alice", "POST", "settings", `{"project":"proj-one"}`); c != 403 {
		t.Fatalf("成員不能改:%d %s", c, b)
	}
	if c, b := do("boss", "POST", "settings", `{"project":"proj-evil"}`); c != 403 || strings.Contains(b, "proj-one") {
		t.Fatalf("不在清單 403,而且不洩漏清單:%d %s", c, b)
	}
	if c, b := do("boss", "POST", "settings", `{"project":"proj-one","services":["api"],"jobs":["nightly"]}`); c != 200 || !strings.Contains(b, `"auth":"adc"`) || !strings.Contains(b, `"saved":true`) {
		t.Fatalf("%d %s", c, b)
	}
	if c, b := do("alice", "GET", "settings", ""); c != 200 || !strings.Contains(b, `"allowedProjects":["proj-one"]`) {
		t.Fatalf("%d %s", c, b)
	}
	if c, b := do("alice", "GET", "overview", ""); c != 200 || !strings.Contains(b, `"id":"api"`) || strings.Contains(b, `"id":"web"`) {
		t.Fatalf("%d %s", c, b)
	}
	if c, _ := do("alice", "GET", "overview?refresh=1", ""); c != 200 {
		t.Fatal(c)
	}
	if c, b := do("alice", "GET", "revisions?service=api", ""); c != 200 || !strings.Contains(b, "api-00002") {
		t.Fatalf("%d %s", c, b)
	}
	if c, _ := do("alice", "GET", "revisions?service=web", ""); c != 403 {
		t.Fatal(c)
	}
	if c, b := do("alice", "GET", "executions?job=nightly", ""); c != 200 || !strings.Contains(b, `"status":"failed"`) {
		t.Fatalf("%d %s", c, b)
	}
	if c, _ := do("alice", "GET", "logs?service=api&severity=warning&hours=3&limit=5&contains=x", ""); c != 200 {
		t.Fatal(c)
	}
	if c, _ := do("alice", "GET", "logs?service=api&hours=abc", ""); c != 400 {
		t.Fatalf("hours 不是整數:%d", c)
	}
	if c, _ := do("alice", "GET", "logs", ""); c != 400 {
		t.Fatalf("logs 要 service 或 job:%d", c)
	}
	if c, b := do("alice", "GET", "metrics?service=api&hours=6", ""); c != 200 || !strings.Contains(b, `"totals"`) {
		t.Fatalf("%d %s", c, b)
	}
	if c, _ := do("alice", "DELETE", "overview", ""); c != 405 {
		t.Fatalf("只有 GET:%d", c)
	}
	if c, _ := do("alice", "GET", "unknown", ""); c != 404 {
		t.Fatal(c)
	}
}

func TestGCPUpstreamCallCounter(t *testing.T) { // 守住「懶讀」:建立 reader、讀設定都不碰上游
	e := newGCPEnv(t)
	var n atomic.Int32
	e.g.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { n.Add(1) })
	newGCPReader(e.deps)
	e.r.GetSettings(context.Background(), e.alice, "o1")
	time.Sleep(50 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatal("沒有人要資料就不能打上游(不輪詢)")
	}
}

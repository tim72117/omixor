package visitors_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"omixor-core/api"
	"omixor-core/client"
	"omixor-core/evoleap/evoleaptest"
	"omixor-core/modules/visitors"
	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
	"omixor-core/storetest"
)

// 測試環境:真的 core/api 路由 + 內嵌 PostgreSQL + 真的模組接線,只有「對外連線」換成假的網站後台(fakeSite)。
// 時鐘可以往前撥(env.advance),驗證快取 60 秒、重新整理 10 秒的節流與限流退避。

const (
	siteHost  = "site.example.com"
	siteBase  = "https://" + siteHost
	siteToken = "adm_SecretAdminTokenValue0123456789"
	o1        = "/api/orgs/o1/integrations/visitors/"
	credPath  = "/api/orgs/o1/integrations/credentials/visitors"
)

// 依 evoleap store.AdminOverview 的格式:Go 的 nil slice 是 null、時間是 RFC 3339(有時帶小數秒)
const siteFixture = `{
  "users": 12, "activeUsers": 5, "guests": 340,
  "lessons": [
    {"lesson": "l0/0.0", "learners": 4, "completed": 2, "avgPercent": 63.5, "guestViews": 120, "guestVisitors": 90,
     "guestWatchedMs": 3600000, "guestBots": 7, "guestTracked": 100, "guestReady": 92, "guestFailed": 3,
     "guestPlayed": 40, "guestIdleVisibleMs": 15000, "guestReadyAvgMs": 1800},
    {"lesson": "gate:/courses/tools/0", "guestTracked": 5, "guestBots": 1},
    {"lesson": "page:/", "guestTracked": 30},
    {"lesson": "l0/0.1", "learners": 0, "completed": 0, "avgPercent": 0, "guestViews": 10, "guestVisitors": 8,
     "guestWatchedMs": 0, "guestBots": 0, "guestTracked": 10, "guestReady": 9, "guestFailed": 0,
     "guestPlayed": 2, "guestIdleVisibleMs": 0, "guestReadyAvgMs": 2100}
  ],
  "guestStats": {
    "devices": [{"name": "mobile", "count": 70}, {"name": "bot", "count": 7}],
    "sources": null,
    "errors": [{"name": "timeout", "count": 3}],
    "idleVisible": [{"name": "<10s", "count": 30}],
    "idleVisits": [{"lesson": "l0/0.0", "device": "mobile", "source": "google.com", "readyMs": 1500, "loadError": "",
                    "visibleMs": 8000, "events": [{"t": 1200, "e": "ready"}, {"t": 7000, "e": "leave:/"}],
                    "openedAt": "2026-11-10T08:00:00.123456Z"}],
    "homePaths": [{"steps": [{"lesson": "page:/", "played": false}, {"lesson": "l0/0.0", "played": true}], "count": 9, "played": 6}],
    "homeVisits": 55,
    "homeStays": [{"guest": "a1b2c3d4", "device": "desktop", "source": "", "visits": 3, "totalMs": 95000,
                   "longestMs": 60000, "maxScroll": 75, "lastOpened": "2026-11-10T09:30:00Z"}],
    "login": {"visits": 14, "outcomes": [{"name": "google", "count": 4}], "next": null, "fails": null,
              "googleReady": 12, "googleReadyAvgMs": 900, "googleFailed": 1, "googleErrors": null}
  }
}`

// fakeSite 假的網站後台:只認 siteToken,記下每次請求的主機、路徑與 query、Authorization;status、headers、body 可以臨時換掉(模擬出錯與限流)
type fakeSite struct {
	mu      sync.Mutex
	hosts   []string
	queries []string // 每次請求的 path?query
	auths   []string
	status  int // 0 = 照常(token 對回 200)
	headers map[string]string
	body    string // "" = siteFixture
}

func (f *fakeSite) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hosts = append(f.hosts, r.URL.Hostname())
	f.queries = append(f.queries, r.URL.RequestURI())
	f.auths = append(f.auths, r.Header.Get("Authorization"))
	status, body := f.status, f.body
	switch {
	case r.URL.Hostname() != siteHost || r.URL.Path != "/api/admin/overview":
		status, body = 404, `{"error":"not found"}`
	case status != 0:
	case r.Header.Get("Authorization") != "Bearer "+siteToken:
		status, body = 401, `{"error":"unauthorized"}`
	default:
		status = 200
		if body == "" {
			body = siteFixture
		}
	}
	resp := &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
	for k, v := range f.headers {
		resp.Header.Set(k, v)
	}
	return resp, nil
}

// set 臨時換掉回應(status = 0 恢復正常)
func (f *fakeSite) set(status int, headers map[string]string, body string) {
	f.mu.Lock()
	f.status, f.headers, f.body = status, headers, body
	f.mu.Unlock()
}

func (f *fakeSite) hitCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries)
}

func (f *fakeSite) lastQuery() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.queries[len(f.queries)-1]
}

// contacted 有沒有連過這台主機
func (f *fakeSite) contacted(host string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range f.hosts {
		if h == host {
			return true
		}
	}
	return false
}

type env struct {
	t     *testing.T
	srv   *httptest.Server
	st    store.Store
	svc   *service.Service
	site  *fakeSite
	clock atomic.Int64 // 往前撥的奈秒
}

// newEnv 組織 o1:boss 是管理員、alice 是成員、carol 不是成員(只在 o2,已登入);有加密金鑰;功能 monitoring.visitors 已開
func newEnv(t *testing.T, withKey bool) (*env, *client.Client, *client.Client) {
	t.Helper()
	e := &env{t: t, site: &fakeSite{}, st: storetest.New(t)}
	visitors.UseTestConfig(t, visitors.Config{}, e.site, nil)
	e.svc = &service.Service{Store: e.st, Evoleap: evoleaptest.Me(t).URL, Bootstrap: "boss@example.com", TTL: 90 * 24 * time.Hour, LoginPerIP: 1000, LoginTotal: 1000,
		Now: func() time.Time { return time.Now().Add(time.Duration(e.clock.Load())) }}
	if withKey {
		box, err := secretbox.NewAES(bytes.Repeat([]byte{1}, 32))
		if err != nil {
			t.Fatal(err)
		}
		e.svc.Secrets = box
	}
	e.srv = httptest.NewServer(api.New(e.svc).Handler())
	t.Cleanup(e.srv.Close)
	boss := e.login("evo-boss")
	if _, err := boss.CreateOrg("o1", "組織一"); err != nil {
		t.Fatal(err)
	}
	if _, err := boss.SaveMember("o1", "alice@example.com", "member"); err != nil {
		t.Fatal(err)
	}
	if _, err := boss.CreateOrg("o2", "組織二"); err != nil {
		t.Fatal(err)
	}
	if _, err := boss.SaveMember("o2", "carol@example.com", "member"); err != nil {
		t.Fatal(err)
	}
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"monitoring.visitors": true}}); err != nil {
		t.Fatal(err)
	}
	return e, boss, e.login("evo-alice")
}

func (e *env) advance(d time.Duration) { e.clock.Add(int64(d)) }

func (e *env) login(evo string) *client.Client {
	e.t.Helper()
	c := client.New(e.srv.URL)
	r, err := c.LoginWithEvoleap(evo, "test")
	if err != nil {
		e.t.Fatalf("%s 登入:%v", evo, err)
	}
	tok := r.Token
	c.Token = func() string { return tok }
	return c
}

// call 用 auth(Authorization 的值,空 = 不帶)送請求
func (e *env) call(auth, method, path, body string) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// as 用 c 的 token 送請求
func (e *env) as(c *client.Client, method, path, body string) (int, string) {
	e.t.Helper()
	return e.call(c.Token(), method, path, body)
}

// want 狀態碼要對,回應不含任何機密
func (e *env) want(code, got int, out, what string, notIn ...string) {
	e.t.Helper()
	if got != code {
		e.t.Fatalf("%s:要 %d,實際 %d %s", what, code, got, out)
	}
	for _, s := range append(notIn, siteToken) {
		if strings.Contains(out, s) {
			e.t.Fatalf("%s:回應含有機密 %q:%s", what, s, out)
		}
	}
}

// setup 管理員設好網址並存好憑證(都要成功)
func (e *env) setup(boss *client.Client) {
	e.t.Helper()
	code, out := e.as(boss, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`","name":"Evoleap"}`)
	e.want(200, code, out, "設定網址")
	code, out = e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(200, code, out, "存憑證")
}

// result 取回應 {"result": …} 裡的物件
func result(t *testing.T, out string) map[string]any {
	t.Helper()
	var m struct{ Result map[string]any }
	if err := json.Unmarshal([]byte(out), &m); err != nil || m.Result == nil {
		t.Fatalf("不是 {result: 物件}:%s", out)
	}
	return m.Result
}

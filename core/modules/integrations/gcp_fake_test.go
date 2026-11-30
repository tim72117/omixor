package integrations

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// GCP 測試用的假東西:時鐘、權限、設定存放、假的 Google(metadata、token 端點、Cloud Run、Logging、Monitoring)。

// fakeAccess:users 的 id → 所屬組織;admins 的 id → 管理的組織
type fakeAccess struct{ members, admins map[string][]string }

func (f fakeAccess) in(m map[string][]string, p *model.Principal, org string) bool {
	return p != nil && gcpContains(m[p.User.ID], org)
}

func (f fakeAccess) RequireViewer(p *model.Principal, org string) error {
	if f.in(f.members, p, org) || f.in(f.admins, p, org) {
		return nil
	}
	return service.Fail(403, "not a member")
}

func (f fakeAccess) RequireOrgAdmin(p *model.Principal, org string) error {
	if f.in(f.admins, p, org) {
		return nil
	}
	return service.Fail(403, "not an admin")
}

func (f fakeAccess) RequireFeature(string, string) error { return nil }

type memSettings struct {
	mu sync.Mutex
	m  map[string]GCPSettings
}

func (s *memSettings) Load(org string) (GCPSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x, ok := s.m[org]; ok {
		return x, nil
	}
	return DefaultGCPSettings(), nil
}

func (s *memSettings) Update(_ *model.Principal, org, _ string, apply func(GCPSettings) (GCPSettings, error)) (GCPSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.m[org]
	if !ok {
		cur = DefaultGCPSettings()
	}
	x, err := apply(cur)
	if err != nil {
		return GCPSettings{}, err
	}
	x.Saved = true
	if s.m == nil {
		s.m = map[string]GCPSettings{}
	}
	s.m[org] = x
	return x, nil
}

// fakeTokens:org → 服務帳戶金鑰(沒有的組織回 ErrNoCredential)
type fakeTokens map[string]string

func (f fakeTokens) Token(_ context.Context, org, kind string) (Cred, error) {
	if s, ok := f[org]; ok && kind == CredGCP {
		return Cred{Kind: kind, Method: "service_account", Secret: s}, nil
	}
	return Cred{}, ErrNoCredential
}

const (
	adcToken = "ya29.ADC-ACCESS-TOKEN-0123456789"
	saToken  = "ya29.SA-ACCESS-TOKEN-0123456789"
	saEmail  = "reader@proj-one.iam.gserviceaccount.com"
)

var (
	testKeyOnce sync.Once
	testKey     *rsa.PrivateKey
)

func gcpTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	testKeyOnce.Do(func() {
		var err error
		if testKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	return testKey
}

// gcpTestSAJSON 服務帳戶金鑰檔(私鑰是測試用的);tokenURI 故意放一個不該被連的網址
func gcpTestSAJSON(t *testing.T, tokenURI string) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(gcpTestKey(t))
	if err != nil {
		t.Fatal(err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	b, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": saEmail, "private_key": pemKey,
		"private_key_id": "kid-1", "token_uri": tokenURI})
	return string(b)
}

// fakeGoogle 一台假的 Google:全部服務放在同一個 httptest 伺服器(用路徑分開)
type fakeGoogle struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	hits     map[string]int                                      // 路徑 → 次數
	bodies   map[string][]string                                 // 路徑 → 收到的請求 body
	override map[string]func(http.ResponseWriter, *http.Request) // 路徑 → 蓋掉預設行為
	gate     chan struct{}                                       // 非 nil:services 列表要等它關閉才回(測 singleflight)
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	g := &fakeGoogle{t: t, hits: map[string]int{}, bodies: map[string][]string{}, override: map[string]func(http.ResponseWriter, *http.Request){}}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGoogle) hit(path string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.hits[path]
}

func (g *fakeGoogle) body(path string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.bodies[path]...)
}

func (g *fakeGoogle) set(path string, h func(http.ResponseWriter, *http.Request)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.override[path] = h
}

func (g *fakeGoogle) reply(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func (g *fakeGoogle) serve(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(b)) // 覆蓋行為的 handler 還要能讀
	g.mu.Lock()
	g.hits[r.URL.Path]++
	g.bodies[r.URL.Path] = append(g.bodies[r.URL.Path], string(b))
	h := g.override[r.URL.Path]
	gate := g.gate
	g.mu.Unlock()
	if h != nil {
		h(w, r)
		return
	}
	switch p := r.URL.Path; {
	case p == "/computeMetadata/v1/instance/service-accounts/default/token":
		g.reply(w, 200, `{"access_token":"`+adcToken+`","expires_in":3600,"token_type":"Bearer"}`)
	case p == "/token":
		g.reply(w, 200, `{"access_token":"`+saToken+`","expires_in":3600,"token_type":"Bearer"}`)
	case strings.HasPrefix(p, "/v2/") || strings.HasPrefix(p, "/v3/"):
		if got := r.Header.Get("Authorization"); got != "Bearer "+adcToken && got != "Bearer "+saToken {
			g.reply(w, 401, `{"error":{"message":"bad token `+got+`"}}`)
			return
		}
		if gate != nil && strings.HasSuffix(p, "/services") {
			<-gate
		}
		g.reply(w, 200, g.data(p))
	}
}

// data 各路徑的預設回應
func (g *fakeGoogle) data(p string) string {
	switch {
	case strings.HasSuffix(p, "/services"):
		return `{"services":[` + svcJSON("api", "api-00002", "api-00002") + `,` + svcJSON("web", "web-00009", "web-00008") + `]}`
	case strings.HasSuffix(p, "/jobs"):
		return `{"jobs":[{"name":"projects/p/locations/r/jobs/nightly","latestCreatedExecution":{"name":"projects/p/locations/r/jobs/nightly/executions/nightly-abc","createTime":"2026-05-01T10:00:00.123456789Z","completionTime":"2026-05-01T10:01:00Z","completionStatus":"EXECUTION_FAILED"}},{"name":"projects/p/locations/r/jobs/other"}]}`
	case strings.HasSuffix(p, "/revisions"):
		return `{"revisions":[{"name":"projects/p/locations/r/services/api/revisions/api-00001","createTime":"2026-04-01T00:00:00Z","containers":[{"image":"gcr.io/p/api:v1"}]},{"name":"projects/p/locations/r/services/api/revisions/api-00002","createTime":"2026-05-01T00:00:00Z","containers":[{"image":"gcr.io/p/api:v2"}],"conditions":[{"type":"Ready","state":"CONDITION_SUCCEEDED"}]}]}`
	case strings.HasSuffix(p, "/executions"):
		return `{"executions":[{"name":"e/old","createTime":"2026-04-30T10:00:00Z","succeededCount":1,"taskCount":1,"completionTime":"2026-04-30T10:01:00Z"},{"name":"e/new","createTime":"2026-05-01T10:00:00Z","startTime":"2026-05-01T10:00:05Z","completionTime":"2026-05-01T10:01:05Z","failedCount":1,"taskCount":1,"conditions":[{"state":"CONDITION_FAILED","message":"boom"}]}]}`
	case strings.HasSuffix(p, "/timeSeries"):
		return `{"timeSeries":[{"metric":{"labels":{"response_code_class":"2xx"}},"points":[{"interval":{"endTime":"2026-05-01T11:00:00Z"},"value":{"int64Value":"90"}}]},{"metric":{"labels":{"response_code_class":"5xx"}},"points":[{"interval":{"endTime":"2026-05-01T11:00:00Z"},"value":{"int64Value":"10"}}]}]}`
	}
	return `{}`
}

func svcJSON(name, created, ready string) string {
	return `{"name":"projects/p/locations/r/services/` + name + `","uri":"https://` + name + `.run.app","latestCreatedRevision":"projects/p/locations/r/services/` + name + `/revisions/` + created +
		`","latestReadyRevision":"projects/p/locations/r/services/` + name + `/revisions/` + ready + `","terminalCondition":{"state":"CONDITION_SUCCEEDED"},` +
		`"template":{"containers":[{"image":"gcr.io/p/` + name + `:v2"}],"scaling":{"maxInstanceCount":5}},"updateTime":"2026-05-01T00:00:00.123456Z"}`
}

// gcpEnv 一組測試環境:組織 o1(成員 alice、管理員 boss,ADC,允許 proj-one)、o2(管理員 carol,有自己的金鑰)
type gcpEnv struct {
	t     *testing.T
	g     *fakeGoogle
	clock *testClock
	set   *memSettings
	r     *gcpReader
	deps  gcpDeps

	boss, alice, carol, mallory *model.Principal
}

func newGCPEnv(t *testing.T) *gcpEnv {
	t.Helper()
	g := newFakeGoogle(t)
	e := &gcpEnv{t: t, g: g, clock: newTestClock(time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)), set: &memSettings{}}
	pr := func(id string) *model.Principal { return &model.Principal{User: model.User{ID: id}} }
	e.boss, e.alice, e.carol, e.mallory = pr("boss"), pr("alice"), pr("carol"), pr("mallory")
	e.deps = gcpDeps{
		Access: fakeAccess{members: map[string][]string{"alice": {"o1"}}, admins: map[string][]string{"boss": {"o1"}, "carol": {"o2"}}},
		Tokens: fakeTokens{"o2": gcpTestSAJSON(t, "http://127.0.0.1:1/never"+"-used")},
		Doer:   &http.Client{Timeout: 5 * time.Second}, Settings: e.set,
		Allow:        GCPAllowList{"o1": {"proj-one"}},
		Now:          e.clock.Now,
		Endpoints:    gcpEndpoints{Run: g.srv.URL, Logging: g.srv.URL, Monitoring: g.srv.URL, Token: g.srv.URL + "/token"},
		MetadataBase: g.srv.URL,
	}
	e.r = newGCPReader(e.deps)
	return e
}

// configure 直接寫設定(跳過驗證),給讀取測試用
func (e *gcpEnv) configure(org, project string, services, jobs []string) {
	e.set.Update(nil, org, "save", func(c GCPSettings) (GCPSettings, error) {
		c.Project, c.Region, c.Services, c.Jobs = project, "asia-east1", gcpNonNil(services), gcpNonNil(jobs)
		return c, nil
	})
}

// kit 測試用的 module.API:X-User 標頭決定身分(空 = 沒登入)
func gcpTestKit() module.API {
	return module.API{
		Authed: func(h module.Handler) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				id := r.Header.Get("X-User")
				if id == "" {
					http.Error(w, `{"error":"login required"}`, 401)
					return
				}
				h(w, r, &model.Principal{User: model.User{ID: id}})
			}
		},
		Reply: func(w http.ResponseWriter, v any, err error) {
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				code := 500
				if se, ok := err.(*service.Error); ok {
					code = se.Code
				}
				w.WriteHeader(code)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": v})
		},
		Read: func(r *http.Request, v any) error { return json.NewDecoder(r.Body).Decode(v) },
		Bad: func(w http.ResponseWriter, err error) {
			http.Error(w, `{"error":"bad request"}`, 400)
		},
	}
}

func asServiceError(err error) *service.Error {
	var se *service.Error
	if errors.As(err, &se) {
		return se
	}
	return nil
}

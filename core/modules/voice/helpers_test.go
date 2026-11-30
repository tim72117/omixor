package voice_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"omixor-core/api"
	"omixor-core/api/apitest"
	"omixor-core/client"
	"omixor-core/evoleap/evoleaptest"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/modules/voice"
	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
	"omixor-core/storetest"
)

// 測試環境:真的 core/api 路由 + 內嵌 PostgreSQL + 真的模組接線與遷移,只有「對外連線」換成假的網站後台(fakeSite)。
// api.Session 讓 cookie 認證的請求帶 Browser = true(像 server 的網頁登入層),用來測「只有網頁登入的人能發佈」。
// 時鐘可以往前撥(env.advance),驗證租約逾時。

const (
	siteHost  = "site.example.com"
	siteBase  = "https://" + siteHost
	siteToken = "adm_SecretAdminTokenValue0123456789"
	o1        = "/api/orgs/o1/integrations/voice/"
	credPath  = "/api/orgs/o1/integrations/credentials/voice"
	script1   = "web/src/content/live/launch/2.1.voice.json"
	script2   = "web/src/content/live/launch/2.2.voice.json"
)

type putRec struct{ path, query, body string }

// fakeSite 假的網站後台:只認 siteToken。驗證用 GET /api/admin/overview;發佈用 PUT /api/admin/scripts/<路徑>(存起來)與 GET /api/scripts/<路徑>(讀回)
type fakeSite struct {
	mu        sync.Mutex
	files     map[string]string
	puts      []putRec
	auths     []string
	hosts     []string
	putStatus int                            // 0 = 照常
	tamper    func(path, body string) string // 讀回時改內容(模擬網站沒寫對)
	reformat  bool                           // 讀回時重新排版 JSON(內容一樣)
}

func (f *fakeSite) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hosts = append(f.hosts, r.URL.Hostname())
	f.auths = append(f.auths, r.Header.Get("Authorization"))
	status, body := 404, `{"error":"not found"}`
	switch {
	case r.URL.Hostname() != siteHost:
	case r.Header.Get("Authorization") != "Bearer "+siteToken:
		status, body = 401, `{"error":"unauthorized"}`
	case r.Method == "GET" && r.URL.Path == "/api/admin/overview":
		status, body = 200, `{"users":1}`
	case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/admin/scripts/"):
		b, _ := io.ReadAll(r.Body)
		p := strings.TrimPrefix(r.URL.Path, "/api/admin/scripts/")
		f.puts = append(f.puts, putRec{p, r.URL.RawQuery, string(b)})
		if f.putStatus != 0 {
			status, body = f.putStatus, `{"error":"detail SECRETDETAIL"}`
			break
		}
		if f.files == nil {
			f.files = map[string]string{}
		}
		f.files[p] = string(b)
		status, body = 200, `{"ok":true}`
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/scripts/"):
		p := strings.TrimPrefix(r.URL.Path, "/api/scripts/")
		if s, ok := f.files[p]; ok {
			status, body = 200, s
			if f.tamper != nil {
				body = f.tamper(p, s)
			}
			if f.reformat {
				var v any
				_ = json.Unmarshal([]byte(s), &v)
				b, _ := json.MarshalIndent(v, "", "      ")
				body = string(b)
			}
		}
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
}

func (f *fakeSite) putCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.puts)
}

func (f *fakeSite) contacted() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.hosts) > 0
}

type env struct {
	t     *testing.T
	srv   *httptest.Server
	st    *store.PG
	svc   *service.Service
	site  *fakeSite
	clock atomic.Int64
}

// newEnv 組織 o1:boss 是管理員、alice 是成員、carol 不是 o1 成員(只在 o2);有加密金鑰;功能 pipelines.voice 已開;模組遷移已跑
func newEnv(t *testing.T) (*env, *client.Client, *client.Client) {
	t.Helper()
	e := &env{t: t, site: &fakeSite{}, st: storetest.New(t)}
	if err := module.Migrate(t.Context(), e.st, t.Logf); err != nil {
		t.Fatal(err)
	}
	voice.UseTestConfig(t, voice.Config{}, e.site, nil)
	e.svc = &service.Service{Store: e.st, Evoleap: evoleaptest.Me(t).URL, Bootstrap: "boss@example.com", TTL: 90 * 24 * time.Hour, LoginPerIP: 1000, LoginTotal: 1000,
		Now: func() time.Time { return time.Now().Add(time.Duration(e.clock.Load())) }}
	box, err := secretbox.NewAES(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Secrets = box
	a := api.New(e.svc)
	a.Session = apitest.BrowserSession()
	e.srv = httptest.NewServer(a.Handler())
	t.Cleanup(e.srv.Close)
	boss := e.login("evo-boss")
	for _, o := range []string{"o1", "o2"} {
		if _, err := boss.CreateOrg(o, o); err != nil {
			t.Fatal(err)
		}
	}
	// boss 要是兩個組織的「成員」(瀏覽器裡伺服器管理員當一般成員,靠組織管理員身分做事)
	for _, m := range [][3]string{{"o1", "alice@example.com", "member"}, {"o2", "carol@example.com", "member"}, {"o1", "boss@example.com", "admin"}, {"o2", "boss@example.com", "admin"}} {
		if _, err := boss.SaveMember(m[0], m[1], m[2]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"pipelines.voice": true}}); err != nil {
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

func (e *env) principal(c *client.Client) *model.Principal {
	e.t.Helper()
	p, err := e.svc.Authenticate(c.Token())
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

// web 這個人的網頁登入 session(cookie 用的 token)
func (e *env) web(c *client.Client) string {
	e.t.Helper()
	return apitest.WebToken(e.t, e.svc, c.Token())
}

// call 用 auth(Authorization 的值,空 = 不帶)送請求
func (e *env) call(auth, method, path, body string) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	return e.do(req)
}

func (e *env) do(req *http.Request) (int, string) {
	e.t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// as 用 c 的 omx_ token 送請求
func (e *env) as(c *client.Client, method, path, body string) (int, string) {
	e.t.Helper()
	return e.call(c.Token(), method, path, body)
}

// browser 像畫面一樣呼叫(apitest.BrowserRequest)
func (e *env) browser(web, method, path, body string) (int, string) {
	e.t.Helper()
	return e.do(apitest.BrowserRequest(e.t, e.srv.URL, web, method, path, body))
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
	code, out := e.as(boss, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`","bucket":"shuttle-voice"}`)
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

func resultList(t *testing.T, out string) []map[string]any {
	t.Helper()
	var m struct{ Result []map[string]any }
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("不是 {result: 清單}:%s", out)
	}
	return m.Result
}

// enqueue 管理員送一個 batch 工作,回傳 id
func (e *env) enqueue(boss *client.Client, kind, script string) string {
	e.t.Helper()
	b, _ := json.Marshal(map[string]any{"kind": kind, "script": script})
	code, out := e.as(boss, "POST", o1+"jobs", string(b))
	e.want(200, code, out, "送出工作")
	return result(e.t, out)["id"].(string)
}

// next 代理領工作:回傳 job(沒有 = nil)
func (e *env) next(c *client.Client, agent string, caps ...string) map[string]any {
	e.t.Helper()
	b, _ := json.Marshal(map[string]any{"agent": agent, "caps": caps})
	code, out := e.as(c, "POST", o1+"agent/next", string(b))
	e.want(200, code, out, "領工作")
	j, _ := result(e.t, out)["job"].(map[string]any)
	return j
}

func (e *env) report(c *client.Client, id string, body map[string]any) (int, string) {
	e.t.Helper()
	b, _ := json.Marshal(body)
	return e.as(c, "POST", o1+"agent/jobs/"+id+"/report", string(b))
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// voiceFile 一份回報用的檔案:before 是舊內容(空 = 新檔),n 讓內容不同
func voiceFile(path string, n int, before string) map[string]any {
	after := fmt.Sprintf("{\n  \"clips\": {\n    \"hello %d\": {\"file\": \"launch/a%d.mp3\", \"ms\": 1200}\n  }\n}\n", n, n)
	return map[string]any{"path": path, "before": before, "after": after, "sha256": sha(after)}
}

func audioOK(n int) map[string]any {
	return map[string]any{"segment": fmt.Sprintf("seg%d", n), "url": fmt.Sprintf("https://storage.googleapis.com/shuttle-voice/launch/a%d.mp3", n), "seconds": 1.2}
}

// done 讓代理把一個工作做完:領到後回報 done(files 是 voiceFile 的結果),回傳 job id
func (e *env) doneJob(boss *client.Client, script string, files ...map[string]any) string {
	e.t.Helper()
	id := e.enqueue(boss, "batch", script)
	if j := e.next(boss, "a1"); j == nil || j["id"] != id {
		e.t.Fatalf("領到的不是剛送出的:%v", j)
	}
	code, out := e.report(boss, id, map[string]any{"state": "done", "message": "2 clips", "result": map[string]any{"files": files, "audio": []any{audioOK(1)}, "log": "ok"}})
	e.want(200, code, out, "回報完成")
	return id
}

package facebook_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"omixor-core/api"
	"omixor-core/api/apitest"
	"omixor-core/client"
	"omixor-core/egress"
	"omixor-core/evoleap/evoleaptest"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/modules/facebook"
	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
	"omixor-core/storetest"
)

// 測試環境:真的 core/api 路由 + 內嵌 PostgreSQL(含模組遷移)+ 真的模組接線,只有「對外連線」換成假的 Graph 伺服器(fakeGraph,httptest)。
// 時鐘可以往前撥(env.advance),驗證快取 60 秒、重新整理 10 秒的節流與限流退避。

const (
	pageA = "111111111111"
	pageB = "222222222222"
	tokA  = "EAAB_SecretPageTokenAAAA0123456789"
	tokB  = "EAAB_SecretPageTokenBBBB0123456789"
	o1    = "/api/orgs/o1/integrations/facebook/"
	credP = "/api/orgs/o1/integrations/credentials/facebook"
)

var secrets = []string{tokA, tokB}

// pagesJSON 兩個專頁的憑證 JSON
var pagesJSON = fmt.Sprintf(`{"pages":[{"id":%q,"token":%q},{"id":%q,"token":%q}]}`, pageA, tokA, pageB, tokB)

// fbReq 假 Graph 收到的一個請求
type fbReq struct {
	Method, Path string
	Query        url.Values
	Auth         string
	CType        string
	Form         url.Values // form 或 multipart 的一般欄位
	File         []byte     // multipart 的 source 檔案
	FileMeta     string     // source 的 Content-Type
	FileName     string
	Raw          string // 原始 body
}

// fakeGraph 假的 Graph API:每個專頁認自己的權杖(Authorization: Bearer);可以臨時換成錯誤、限流
type fakeGraph struct {
	mu   sync.Mutex
	reqs []fbReq
	// 臨時覆寫:status != 0 時所有請求都回這個(帶 headers 與 body)
	status  int
	headers map[string]string
	body    string
	// deprecated:這些指標單獨問會成功,和別的一起問時整批回 code 100(模擬 Meta 淘汰指標)
	dead      map[string]bool
	feedFail  string          // 非空:POST feed 回這個錯誤訊息
	onFeed    func()          // 非 nil:回應 POST feed 之前先呼叫(測試用來卡住發佈;裡面不能再呼叫 fakeGraph,鎖還握著)
	published map[string]bool // 貼文 id → 已發佈(取消排程的前置檢查用)
	photos    int
	bad       map[string]bool // 專頁 id → 權杖失效(回 code 190)
	accounts  []any           // 非 nil:/me/accounts 回這些(login_test.go)
	srv       *httptest.Server
}

func newGraph(t *testing.T) *fakeGraph {
	f := &fakeGraph{dead: map[string]bool{}, published: map[string]bool{}, bad: map[string]bool{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func graphError(w http.ResponseWriter, status, code int, msg string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": msg, "type": "OAuthException", "code": code}})
}

func (f *fakeGraph) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rq := fbReq{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Auth: r.Header.Get("Authorization"), CType: r.Header.Get("Content-Type")}
	b, _ := io.ReadAll(r.Body)
	rq.Raw = string(b)
	if mt, params, err := mime.ParseMediaType(rq.CType); err == nil && strings.HasPrefix(mt, "multipart/") {
		rq.Form = url.Values{}
		mr := multipart.NewReader(bytes.NewReader(b), params["boundary"])
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(p)
			if p.FormName() == "source" {
				rq.File, rq.FileMeta, rq.FileName = data, p.Header.Get("Content-Type"), p.FileName()
			} else {
				rq.Form.Set(p.FormName(), string(data))
			}
		}
	} else if strings.HasPrefix(rq.CType, "application/x-www-form-urlencoded") {
		rq.Form, _ = url.ParseQuery(rq.Raw)
	}
	f.reqs = append(f.reqs, rq)
	w.Header().Set("Content-Type", "application/json")
	if f.status != 0 {
		for k, v := range f.headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.body))
		return
	}
	if f.serveLogin(w, r, rq) { // 換權杖與 /me/accounts(login_test.go)
		return
	}
	// /v24.0/<id>[/<edge>]
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 {
		graphError(w, 404, 803, "Unknown path")
		return
	}
	id, edge := parts[1], ""
	if len(parts) > 2 {
		edge = parts[2]
	}
	page := strings.SplitN(id, "_", 2)[0]
	want := map[string]string{pageA: tokA, pageB: tokB}[page]
	if want == "" || rq.Auth != "Bearer "+want || f.bad[page] {
		graphError(w, 400, 190, "Invalid OAuth access token.")
		return
	}
	out := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case r.Method == "GET" && edge == "" && !strings.Contains(id, "_"):
		out(map[string]any{"id": id, "name": "Page " + id[:3], "category": "Education", "link": "https://fb.example/" + id, "fan_count": 120, "followers_count": 150,
			"picture": map[string]any{"data": map[string]any{"url": "https://img.example/p.png"}}})
	case r.Method == "GET" && edge == "posts":
		out(map[string]any{"data": []any{
			map[string]any{"id": id + "_1", "message": "hello", "created_time": "2026-11-10T08:00:00+0000", "permalink_url": "https://fb.example/1", "is_published": true,
				"status_type": "added_photos", "reactions": map[string]any{"summary": map[string]any{"total_count": 7}}, "comments": map[string]any{"summary": map[string]any{"total_count": 2}}, "shares": map[string]any{"count": 1}},
			map[string]any{"id": id + "_2", "message": "second", "created_time": "2026-11-09T08:00:00+0000"},
		}})
	case r.Method == "GET" && edge == "scheduled_posts":
		out(map[string]any{"data": []any{
			map[string]any{"id": id + "_9", "message": "later", "scheduled_publish_time": 1893456000, "is_published": false},
			map[string]any{"id": id + "_8", "message": "sooner", "scheduled_publish_time": 1893000000, "is_published": false},
		}})
	case r.Method == "GET" && edge == "insights":
		f.insights(w, id, r.URL.Query().Get("metric"))
	case r.Method == "GET": // 單一貼文(取消排程的前置檢查)
		pub := f.published[id]
		out(map[string]any{"id": id, "is_published": pub, "scheduled_publish_time": 1893456000})
	case r.Method == "DELETE":
		out(map[string]any{"success": true})
	case r.Method == "POST" && edge == "photos":
		f.photos++
		out(map[string]any{"id": fmt.Sprintf("photo%d", f.photos)})
	case r.Method == "POST" && edge == "feed":
		if f.onFeed != nil {
			f.onFeed()
		}
		if f.feedFail != "" {
			graphError(w, 400, 368, f.feedFail+" token="+want) // 故意夾帶權杖:輸出必須被遮掉
			return
		}
		out(map[string]any{"id": id + "_" + fmt.Sprint(len(f.reqs))})
	default:
		graphError(w, 404, 803, "Unsupported "+r.Method+" "+r.URL.Path)
	}
}

func (f *fakeGraph) insights(w http.ResponseWriter, id, metric string) {
	names := strings.Split(metric, ",")
	var data []any
	for _, n := range names {
		if f.dead[n] {
			if len(names) > 1 {
				graphError(w, 400, 100, "(#100) The value must be a valid insights metric")
				return
			}
			graphError(w, 400, 100, "(#100) The value must be a valid insights metric")
			return
		}
		var vals []any
		switch n {
		case "post_reactions_by_type_total":
			vals = []any{map[string]any{"value": map[string]any{"like": 5, "love": 2}}}
		case "page_follows", "page_fans":
			vals = []any{map[string]any{"value": 100, "end_time": "2026-11-09T08:00:00+0000"}, map[string]any{"value": 110, "end_time": "2026-11-10T08:00:00+0000"}}
		default:
			vals = []any{map[string]any{"value": 10, "end_time": "2026-11-09T08:00:00+0000"}, map[string]any{"value": 15, "end_time": "2026-11-10T08:00:00+0000"}}
		}
		data = append(data, map[string]any{"name": n, "values": vals})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

// set 臨時換掉所有回應(status = 0 恢復正常)
func (f *fakeGraph) set(status int, headers map[string]string, body string) {
	f.mu.Lock()
	f.status, f.headers, f.body = status, headers, body
	f.mu.Unlock()
}

func (f *fakeGraph) hits() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func (f *fakeGraph) all() []fbReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fbReq{}, f.reqs...)
}

// find 符合方法與路徑結尾的請求
func (f *fakeGraph) find(method, suffix string) []fbReq {
	var out []fbReq
	for _, r := range f.all() {
		if r.Method == method && strings.HasSuffix(r.Path, suffix) {
			out = append(out, r)
		}
	}
	return out
}

type env struct {
	t     *testing.T
	srv   *httptest.Server
	pg    *store.PG
	svc   *service.Service
	fg    *fakeGraph
	clock atomic.Int64 // 往前撥的奈秒
}

// newEnv 組織 o1:boss 是管理員、alice 與 bob 是成員、carol 不是成員(只在 o2);有加密金鑰
func newEnv(t *testing.T) (e *env, boss, alice *client.Client) {
	t.Helper()
	e = &env{t: t, fg: newGraph(t), pg: newStore(t)}
	doer, err := egress.NewClient(egress.Options{AllowHTTP: true, Transport: http.DefaultTransport})
	if err != nil {
		t.Fatal(err)
	}
	facebook.UseTestGraph(t, e.fg.srv.URL, doer)
	box, err := secretbox.NewAES(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	e.svc = &service.Service{Store: e.pg, Evoleap: evoleaptest.Me(t).URL, Bootstrap: "boss@example.com", TTL: 90 * 24 * time.Hour, LoginPerIP: 1000, LoginTotal: 1000,
		Now: func() time.Time { return time.Now().Add(time.Duration(e.clock.Load())) }, Secrets: box}
	a := api.New(e.svc)
	a.Session = apitest.BrowserSession()
	e.srv = httptest.NewServer(a.Handler())
	t.Cleanup(e.srv.Close)
	boss = e.login("evo-boss")
	for _, o := range []string{"o1", "o2"} {
		if _, err := boss.CreateOrg(o, o); err != nil {
			t.Fatal(err)
		}
	}
	// 瀏覽器裡伺服器管理員當一般成員:boss 要是 o1 的組織管理員成員才能在網頁上發佈
	if _, err := boss.SaveMember("o1", "boss@example.com", "admin"); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"alice", "bob"} {
		if _, err := boss.SaveMember("o1", m+"@example.com", "member"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := boss.SaveMember("o2", "carol@example.com", "member"); err != nil {
		t.Fatal(err)
	}
	return e, boss, e.login("evo-alice")
}

// newStore 乾淨的資料庫,加跑模組的遷移(草稿表)。結構和範本不同,testdb 會丟棄而不回收(只是慢一點、會印一行說明)
func newStore(t *testing.T) *store.PG {
	t.Helper()
	p := storetest.New(t)
	if err := module.Migrate(context.Background(), p, t.Logf); err != nil {
		t.Fatal(err)
	}
	return p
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

func (e *env) as(c *client.Client, method, path, body string) (int, string) {
	e.t.Helper()
	return e.call(c.Token(), method, path, body)
}

// browser 像畫面一樣呼叫:用 c 這個人的網頁登入 session(發佈與取消排程只收這種)
func (e *env) browser(c *client.Client, method, path, body string) (int, string) {
	e.t.Helper()
	resp, err := http.DefaultClient.Do(apitest.BrowserRequest(e.t, e.srv.URL, apitest.WebToken(e.t, e.svc, c.Token()), method, path, body))
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// want 狀態碼要對,回應不含任何權杖
func (e *env) want(code, got int, out, what string) {
	e.t.Helper()
	if got != code {
		e.t.Fatalf("%s:要 %d,實際 %d %s", what, code, got, out)
	}
	noSecrets(e.t, what, out)
}

func noSecrets(t *testing.T, what, out string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(out, s) {
			t.Fatalf("%s:輸出含有權杖 %q:%s", what, s, out)
		}
	}
}

// setup 管理員存好憑證(兩個專頁,都要成功)
func (e *env) setup(boss *client.Client) {
	e.t.Helper()
	code, out := e.as(boss, "POST", credP, `{"method":"page_tokens","serviceAccountJson":`+mustJSON(pagesJSON)+`}`)
	e.want(200, code, out, "存憑證")
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// result 取回應 {"result": …} 的內容
func result(t *testing.T, out string) map[string]any {
	t.Helper()
	var m struct{ Result map[string]any }
	if err := json.Unmarshal([]byte(out), &m); err != nil || m.Result == nil {
		t.Fatalf("不是 {result: 物件}:%s", out)
	}
	return m.Result
}

func list(t *testing.T, v any) []any {
	t.Helper()
	l, ok := v.([]any)
	if !ok {
		t.Fatalf("不是陣列:%v", v)
	}
	return l
}

// principal 某個登入者的 Principal(MCP 端點用)
func (e *env) principal(c *client.Client) *model.Principal {
	e.t.Helper()
	p, err := e.svc.Authenticate(c.Token())
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }

// agentCredential 建一個角色並領任務,回傳角色憑證(<角色 id>:<密鑰>,Bearer 的值)
func (e *env) agentCredential(boss *client.Client) string {
	e.t.Helper()
	if _, err := boss.SaveAgent("o1", model.Agent{ID: "cto", Name: "cto", Active: true}); err != nil {
		e.t.Fatal(err)
	}
	if _, err := boss.AssignTask("o1", service.TaskInput{AgentID: "cto", Title: "t"}); err != nil {
		e.t.Fatal(err)
	}
	c, err := boss.ClaimTask("o1", service.ClaimInput{AgentID: "cto"})
	if err != nil || c.Credential == nil {
		e.t.Fatal(c, err)
	}
	return "cto:" + c.Credential.Secret
}

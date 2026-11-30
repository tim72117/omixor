package office

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omixor-core/api"
	"omixor-core/backend"
	"omixor-core/client"
	"omixor-core/evoleap/evoleaptest"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
	"omixor-core/storetest"
)

// 端對端:真的 core/api 路由(辦公室模組在 init 登記,所以 api.New 會掛上它的路由與工具)+ 內嵌 PostgreSQL。
// 組織 o1:boss(管理員)、alice(成員);組織 o2:boss、carol(成員)。alice 不是 o2 的成員、carol 不是 o1 的成員。

type env struct {
	t     *testing.T
	srv   *httptest.Server
	svc   *service.Service
	boss  *client.Client
	alice *client.Client
	carol *client.Client
}

// newEnv 先用 opt 設 Hub 的預設(心跳、連線上限…),再建立核心(registry 在第一次用到時才建,用到那時的設定)
func newEnv(t *testing.T, opt Options) *env {
	t.Helper()
	old := defaultOptions
	defaultOptions = opt
	defaultOptions.Logf = func(string, ...any) {}
	t.Cleanup(func() { defaultOptions = old })
	st := storetest.New(t)
	svc := &service.Service{Store: st, Evoleap: evoleaptest.Me(t).URL, Bootstrap: "boss@example.com", TTL: 90 * 24 * time.Hour, LoginPerIP: 1000, LoginTotal: 1000}
	srv := httptest.NewServer(api.New(svc).Handler())
	t.Cleanup(srv.Close)
	e := &env{t: t, srv: srv, svc: svc}
	e.boss = e.login("evo-boss")
	for _, o := range []struct{ id, member string }{{"o1", "alice@example.com"}, {"o2", "carol@example.com"}} {
		if _, err := e.boss.CreateOrg(o.id, o.id); err != nil {
			t.Fatal(err)
		}
		if _, err := e.boss.SaveMember(o.id, o.member, "member"); err != nil {
			t.Fatal(err)
		}
	}
	e.alice, e.carol = e.login("evo-alice"), e.login("evo-carol")
	return e
}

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

// hub 這個組織目前的 Hub(和路由用的同一個)
func (e *env) hub(org string) *Hub { return registryOf(e.svc).hub(org) }

func (e *env) req(c *client.Client, method, path string, body any) (int, map[string]any, http.Header) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if c != nil {
		req.Header.Set("Authorization", "Bearer "+c.Token())
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return resp.StatusCode, out, resp.Header
}

func (e *env) do(c *client.Client, method, path string, body any) (int, map[string]any) {
	code, out, _ := e.req(c, method, path, body)
	return code, out
}

func result(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	r, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("沒有 result:%v", out)
	}
	return r
}

const officeBase = "/api/orgs/%s/office"

func orgPath(org, rest string) string { return strings.Replace(officeBase, "%s", org, 1) + rest }

// officeDir 寫一份測試用的 office3d 資料夾(places.json、白名單檔案與不該開放的檔案),並設成 OMIXOR_OFFICE_DIR
func officeDir(t *testing.T) string {
	t.Helper()
	dir := testDir(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "office.blend"), []byte("secret"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "build_office.py"), []byte("secret"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "office.glb"), []byte(strings.Repeat("glb!", 1000)), 0o644))
	must(os.MkdirAll(filepath.Join(dir, "viewer", "js"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "viewer", "index.html"), []byte("<!doctype html><title>office</title>"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "viewer", "js", "office.js"), []byte("export {}"), 0o644))
	outside := filepath.Join(t.TempDir(), "outside.js") // 指到資料夾外面的符號連結:os.Root 擋
	must(os.WriteFile(outside, []byte("leak"), 0o644))
	must(os.Symlink(outside, filepath.Join(dir, "viewer", "js", "evil.js")))
	setDir(t, dir)
	return dir
}

// ---------------------------------------------------------------------- 宣告

func TestModuleDeclaration(t *testing.T) {
	if !module.Has(ModuleID) {
		t.Fatal("模組沒註冊")
	}
	var m module.Module
	for _, x := range module.All() {
		if x.ID == ModuleID {
			m = x
		}
	}
	if !m.SingleProcess || m.Configure == nil || m.Routes == nil || len(m.Features) != 0 {
		t.Fatalf("要是單行程、有設定與路由、沒有功能開關:%+v", m)
	}
	// 雲端發行不能掛載(單行程),本機放行
	if err := module.RejectSingleProcess("cloud"); err == nil || !strings.Contains(err.Error(), "office") {
		t.Fatalf("雲端要拒絕 office:%v", err)
	}
	if err := module.RejectSingleProcess("local"); err != nil {
		t.Fatalf("本機要放行:%v", err)
	}
	// 工具:名稱、唯讀、英文說明、參數;寫入型的不是唯讀(OAuth 唯讀授權看不到)
	want := map[string]bool{"office_move": false, "office_state": true}
	if len(m.Tools) != len(want) {
		t.Fatalf("工具:%v", m.Tools)
	}
	for _, tl := range m.Tools {
		ro, ok := want[tl.Name]
		if !ok || tl.ReadOnly != ro || tl.Feature != "" {
			t.Errorf("%s:ReadOnly=%v Feature=%q", tl.Name, tl.ReadOnly, tl.Feature)
		}
		if tl.Title == "" || tl.Description == "" || tl.Schema["type"] != "object" || tl.Schema["additionalProperties"] != false {
			t.Errorf("%s 規格不完整", tl.Name)
		}
		for _, s := range []string{tl.Title, tl.Description} {
			for _, r := range s {
				if r > 0x2000 {
					t.Errorf("%s 的說明要是英文:%q", tl.Name, s)
					break
				}
			}
		}
	}
	// 網頁路由:檢視器要用的四條;不含 command(網頁不下命令)
	var web []string
	for _, r := range m.Web.Routes {
		web = append(web, r.Pattern)
		if strings.Contains(r.Pattern, "command") {
			t.Errorf("網頁不該開放 command:%s", r.Pattern)
		}
	}
	if got := strings.Join(web, "|"); got != "GET /api/orgs/{org}/office/state|GET /api/orgs/{org}/office/events|GET /api/orgs/{org}/office/files/{path...}|POST /api/orgs/{org}/office/report" {
		t.Fatalf("網頁路由:%s", got)
	}
	if len(m.Web.Caps.Sections) != 0 || len(m.Web.Caps.Tabs) != 0 {
		t.Fatalf("不新增畫面的區段或分頁:%+v", m.Web.Caps)
	}
	// 模組資訊
	e := newEnv(t, Options{})
	var infos []module.Info
	if err := e.boss.Do("GET", "/api/modules", nil, &infos); err != nil || len(infos) != 1 || infos[0].ID != "office" {
		t.Fatal(infos, err)
	}
}

// ---------------------------------------------------------------------- 權限與組織隔離

func TestRoutesRequireMembership(t *testing.T) {
	officeDir(t)
	e := newEnv(t, Options{})
	routes := []struct{ method, rest string }{
		{"GET", "/state"}, {"POST", "/command"}, {"POST", "/report"}, {"GET", "/events"}, {"GET", "/files/viewer/"}, {"GET", "/files/places.json"},
	}
	body := map[string]any{"text": "ceo return", "viewerId": "x", "type": "state"}
	for _, r := range routes {
		if code, _ := e.do(nil, r.method, orgPath("o1", r.rest), body); code != 401 {
			t.Errorf("未登入 %s %s:%d", r.method, r.rest, code)
		}
		if code, _ := e.do(e.alice, r.method, orgPath("o2", r.rest), body); code != 403 && code != 404 { // alice 不是 o2 的成員
			t.Errorf("非成員 %s %s:%d", r.method, r.rest, code)
		}
		if code, _ := e.do(e.carol, r.method, orgPath("o1", r.rest), body); code != 403 && code != 404 { // carol 不是 o1 的成員
			t.Errorf("非成員 %s %s:%d", r.method, r.rest, code)
		}
		if code, _ := e.do(e.boss, r.method, orgPath("nope", r.rest), body); code != 403 && code != 404 { // 不存在的組織
			t.Errorf("不存在的組織 %s %s:%d", r.method, r.rest, code)
		}
	}
	// 被擋的請求不能留下任何痕跡:沒有建 Hub、沒有命令
	if n := len(registryOf(e.svc).hubs); n != 0 {
		t.Fatalf("被擋的請求不該建 Hub:%d", n)
	}
	if code, out := e.do(e.alice, "GET", orgPath("o1", "/state"), nil); code != 200 || result(t, out)["available"] != true {
		t.Fatalf("成員讀 state:%d %v", code, out)
	}
	if code, _ := e.do(e.alice, "POST", orgPath("o1", "/command"), map[string]any{"text": "ceo return"}); code != 200 {
		t.Fatalf("成員下命令:%d", code)
	}
}

type sseEvent struct{ event, data string }

// openSSE 連 events,事件送進 channel(Authorization 用 c 的 token)
func openSSE(t *testing.T, ctx context.Context, e *env, c *client.Client, org string) (<-chan sseEvent, *http.Response) {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+orgPath(org, "/events"), nil)
	req.Header.Set("Authorization", "Bearer "+c.Token())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan sseEvent, 64)
	if resp.StatusCode != 200 {
		close(ch)
		return ch, resp
	}
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				ev.data = strings.TrimPrefix(line, "data: ")
			case line == "" && ev.event != "":
				ch <- ev
				ev = sseEvent{}
			}
		}
	}()
	return ch, resp
}

func nextEvent(t *testing.T, ch <-chan sseEvent, want string) sseEvent {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("SSE 結束了,還在等 %s", want)
			}
			if ev.event == want {
				return ev
			}
		case <-timeout:
			t.Fatalf("等不到 %s", want)
		}
	}
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等不到:", what)
}

type hello struct {
	ViewerID string `json:"viewerId"`
	Primary  bool   `json:"primary"`
}

func helloOf(t *testing.T, ch <-chan sseEvent) hello {
	t.Helper()
	var h hello
	if err := json.Unmarshal([]byte(nextEvent(t, ch, "hello").data), &h); err != nil || h.ViewerID == "" {
		t.Fatal(h, err)
	}
	return h
}

// 兩個組織各一個檢視器:命令、回報、狀態、命令紀錄都不會跨組織
func TestOrgIsolation(t *testing.T) {
	officeDir(t)
	e := newEnv(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch1, _ := openSSE(t, ctx, e, e.alice, "o1")
	h1 := helloOf(t, ch1)
	ch2, _ := openSSE(t, ctx, e, e.carol, "o2")
	h2 := helloOf(t, ch2)
	if !h1.Primary || !h2.Primary {
		t.Fatal("各組織第一個檢視器都是主檢視器", h1, h2)
	}

	// o1 的命令:o1 的檢視器收到,o2 的沒有
	code, out := e.do(e.alice, "POST", orgPath("o1", "/command"), map[string]any{"text": "ceo go meeting"})
	if code != 200 || result(t, out)["viewers"].(float64) != 1 {
		t.Fatal(code, out)
	}
	nextEvent(t, ch1, "command")
	select {
	case ev := <-ch2:
		if ev.event == "command" {
			t.Fatalf("o2 的檢視器收到 o1 的命令:%v", ev)
		}
	case <-time.After(150 * time.Millisecond):
	}
	// 狀態:o1 有一個命令,o2 沒有;viewerCount 各自 1
	_, s1 := e.do(e.alice, "GET", orgPath("o1", "/state"), nil)
	_, s2 := e.do(e.carol, "GET", orgPath("o2", "/state"), nil)
	if r := result(t, s1); len(r["commands"].([]any)) != 1 || r["viewerCount"].(float64) != 1 {
		t.Fatal(r)
	}
	if r := result(t, s2); len(r["commands"].([]any)) != 0 || r["viewerCount"].(float64) != 1 {
		t.Fatal(r)
	}
	// 拿 o1 檢視器的 viewerId 到 o2 回報:o2 沒有這個檢視器,不採用(也不能改 o2 的狀態)
	code, out = e.do(e.carol, "POST", orgPath("o2", "/report"), map[string]any{"viewerId": h1.ViewerID, "type": "state",
		"agents": []any{map[string]any{"id": "ceo", "state": "walking", "position": []float64{1, 0, 1}}}})
	if code != 200 || result(t, out)["accepted"] != false {
		t.Fatal("跨組織的 viewerId 不該被採用:", code, out)
	}
	_, s2 = e.do(e.carol, "GET", orgPath("o2", "/state"), nil)
	for _, a := range result(t, s2)["agents"].([]any) {
		if a.(map[string]any)["reported"] == true {
			t.Fatal("o2 的角色狀態被改了", a)
		}
	}
	// 同一個 viewerId 在自己的組織回報:採用
	code, out = e.do(e.alice, "POST", orgPath("o1", "/report"), map[string]any{"viewerId": h1.ViewerID, "type": "state",
		"agents": []any{map[string]any{"id": "ceo", "state": "walking", "position": []float64{1, 0, 1}}}})
	if code != 200 || result(t, out)["accepted"] != true {
		t.Fatal(code, out)
	}
	// state 不輸出 viewerId(它是 report 的憑證)
	if b, _ := json.Marshal(s1); strings.Contains(string(b), h1.ViewerID) || strings.Contains(string(b), h2.ViewerID) {
		t.Fatal("state 不能含 viewerId")
	}
	// 每個組織各自一個 Hub
	if e.hub("o1") == e.hub("o2") || e.hub("o1") != e.hub("o1") {
		t.Fatal("每個組織要有自己的 Hub")
	}
}

// ---------------------------------------------------------------------- SSE

func TestSSEFlowHeartbeatAndCleanup(t *testing.T) {
	officeDir(t)
	e := newEnv(t, Options{Heartbeat: 40 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, resp := openSSE(t, ctx, e, e.alice, "o1")
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatal(ct)
	}
	h := helloOf(t, ch)
	nextEvent(t, ch, "snapshot")
	nextEvent(t, ch, "ping")
	nextEvent(t, ch, "ping") // 心跳持續

	// wait:另一個 goroutine 等抵達
	type res struct {
		code int
		out  map[string]any
	}
	waited := make(chan res, 1)
	go func() {
		code, out := e.do(e.alice, "POST", orgPath("o1", "/command"), map[string]any{"action": "goto", "agents": []string{"engineer"}, "target": "meeting", "wait": 5})
		waited <- res{code, out}
	}()
	var cmd struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(nextEvent(t, ch, "command").data), &cmd)
	waitFor(t, "delivered", func() bool { c := e.hub("o1").Command(cmd.ID); return c != nil && c.Status == StatusDelivered })
	e.do(e.alice, "POST", orgPath("o1", "/report"), map[string]any{"viewerId": h.ViewerID, "type": "ack", "commandId": cmd.ID, "results": []any{map[string]any{"agent": "engineer", "ok": true}}})
	e.do(e.alice, "POST", orgPath("o1", "/report"), map[string]any{"viewerId": h.ViewerID, "type": "arrived", "commandId": cmd.ID, "agent": "engineer",
		"arrived": map[string]any{"target": map[string]any{"kind": "place", "id": "meeting"}, "position": []float64{2, 0, 3}, "seated": true, "where": "meeting"}})
	select {
	case r := <-waited:
		rr := result(t, r.out)
		if r.code != 200 || rr["finished"] != true || rr["commands"].([]any)[0].(map[string]any)["status"] != StatusArrived {
			t.Fatal(r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wait 沒有在抵達時回傳")
	}
	// 進行中的命令,用戶端斷線 → 連線清掉、命令算失敗
	_, out := e.do(e.alice, "POST", orgPath("o1", "/command"), map[string]any{"text": "ceo go meeting"})
	id := result(t, out)["id"].(string)
	nextEvent(t, ch, "command")
	cancel()
	waitFor(t, "斷線清理", func() bool { return e.hub("o1").Viewers() == 0 })
	if c := e.hub("o1").Command(id); c.Status != StatusFailed {
		t.Fatalf("%+v", c)
	}
}

// 每個組織的連線上限:超過 503(帶 Retry-After),別的組織不受影響;斷掉一個就能再連
func TestSSEPerOrgCap(t *testing.T) {
	officeDir(t)
	e := newEnv(t, Options{MaxViewers: 1})
	ctx, cancel := context.WithCancel(context.Background())
	ch, _ := openSSE(t, ctx, e, e.alice, "o1")
	helloOf(t, ch)
	_, resp := openSSE(t, context.Background(), e, e.boss, "o1")
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("超過上限要 503:%d", resp.StatusCode)
	}
	resp.Body.Close()
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	ch2, _ := openSSE(t, ctx2, e, e.carol, "o2") // 另一個組織:有自己的名額
	helloOf(t, ch2)
	cancel()
	waitFor(t, "斷線清理", func() bool { return e.hub("o1").Viewers() == 0 })
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	ch3, _ := openSSE(t, ctx3, e, e.alice, "o1")
	helloOf(t, ch3)
}

// 被移出組織:連線在下一次確認時斷掉
func TestSSEEndsWhenMembershipRemoved(t *testing.T) {
	officeDir(t)
	old := membershipRecheck
	membershipRecheck = 50 * time.Millisecond
	t.Cleanup(func() { membershipRecheck = old })
	e := newEnv(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, _ := openSSE(t, ctx, e, e.alice, "o1")
	helloOf(t, ch)
	if err := e.boss.RemoveMember("o1", "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "移出後斷線", func() bool { return e.hub("o1").Viewers() == 0 })
	if code, _ := e.do(e.alice, "GET", orgPath("o1", "/state"), nil); code != 403 && code != 404 {
		t.Fatalf("移出後不能再讀:%d", code)
	}
}

// 寫出失敗(死連線):handler 要結束並把檢視器移除;每次寫出前都設了寫入期限
type deadWriter struct {
	hdr      http.Header
	deadline time.Time
	setCalls int
	block    bool
}

func (d *deadWriter) Header() http.Header { return d.hdr }
func (d *deadWriter) WriteHeader(int)     {}
func (d *deadWriter) Flush()              {}
func (d *deadWriter) SetWriteDeadline(t time.Time) error {
	d.deadline = t
	d.setCalls++
	return nil
}
func (d *deadWriter) Write([]byte) (int, error) {
	if d.block { // 模擬半斷的連線:卡到寫入期限才失敗
		time.Sleep(time.Until(d.deadline))
	}
	return 0, io.ErrClosedPipe
}

func TestSSEWriteFailureUnsubscribes(t *testing.T) {
	old := writeTimeout
	writeTimeout = 100 * time.Millisecond
	t.Cleanup(func() { writeTimeout = old })
	for _, block := range []bool{false, true} {
		hub := NewHub(Options{Dir: t.TempDir(), Logf: func(string, ...any) {}})
		w := &deadWriter{hdr: http.Header{}, block: block}
		done := make(chan struct{})
		go func() {
			serveEvents(w, httptest.NewRequest("GET", "/events", nil), hub, func() error { return nil }, module.API{})
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatalf("block=%v:寫入失敗後 handler 沒有結束", block)
		}
		if hub.Viewers() != 0 {
			t.Fatalf("block=%v:handler 離開後檢視器要被移除", block)
		}
		if w.setCalls == 0 {
			t.Fatal("寫出前沒有設定 write deadline")
		}
	}
}

// ---------------------------------------------------------------------- 命令的輸入

func TestCommandInputValidation(t *testing.T) {
	officeDir(t)
	e := newEnv(t, Options{})
	for _, bad := range []map[string]any{
		{"action": "goto", "agents": []string{"nobody"}, "target": "meeting"},
		{"action": "goto", "agents": []string{"ceo"}, "target": "mars"},
		{"text": "ceo go mars"},
		{},
		{"action": "goto", "agents": []string{"ceo"}, "target": "meeting", "wait": 500},
		{"action": "goto", "agents": []string{"ceo"}, "target": "meeting", "wait": "soon"},
		{"text": strings.Repeat("ceo stop;", MaxCommandsPerSubmit+1)},
		{"text": strings.Repeat("x", MaxTextRunes+1)},
	} {
		code, out := e.do(e.alice, "POST", orgPath("o1", "/command"), bad)
		msg, _ := out["error"].(string)
		if code != 400 || msg == "" {
			t.Errorf("%v → %d %v", bad, code, out)
		}
		for _, r := range msg { // 錯誤訊息會給 MCP 的 LLM 看:英文
			if r > 0x2000 {
				t.Errorf("%v 的錯誤要是英文:%q", bad, msg)
				break
			}
		}
	}
	// 沒有檢視器:回 200,狀態是 no_viewer
	code, out := e.do(e.alice, "POST", orgPath("o1", "/command"), map[string]any{"text": "engineer go meeting"})
	if code != 200 || result(t, out)["commands"].([]any)[0].(map[string]any)["status"] != StatusNoViewer {
		t.Fatal(code, out)
	}
	// 太大的 body(command 上限 64KB):400,不留下命令
	code, _ = e.do(e.alice, "POST", orgPath("o1", "/command"), map[string]any{"text": strings.Repeat("x", maxCommandBody)})
	if code != 400 {
		t.Fatalf("太大的 body:%d", code)
	}
	code, _ = e.do(e.alice, "POST", orgPath("o1", "/report"), map[string]any{"viewerId": strings.Repeat("x", maxReportBody)})
	if code != 400 {
		t.Fatalf("太大的回報:%d", code)
	}
	code, out = e.do(e.alice, "POST", orgPath("o1", "/report"), map[string]any{"type": "hack"})
	if code != 400 {
		t.Fatalf("type 不合法要 400:%d %v", code, out)
	}
}

// ---------------------------------------------------------------------- 靜態檔

func TestStaticServing(t *testing.T) {
	officeDir(t)
	e := newEnv(t, Options{})
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(c *client.Client, org, p string, hdr map[string]string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", e.srv.URL+"/", nil)
		req.URL.RawPath = "" // 原封不動送出(不讓 client 清理路徑)
		req.URL.Opaque = orgPath(org, "/files/"+p)
		if c != nil {
			req.Header.Set("Authorization", "Bearer "+c.Token())
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	// 沒指定檔案 → 導去這個組織的檢視器
	for _, p := range []string{"", "viewer"} {
		resp, _ := get(e.alice, "o1", p, nil)
		if resp.StatusCode != 302 || resp.Header.Get("Location") != "/api/orgs/o1/office/files/viewer/" {
			t.Errorf("%q → %d %s", p, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	resp, body := get(e.alice, "o1", "viewer/", nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || !strings.Contains(body, "office") {
		t.Fatal(resp.StatusCode, resp.Header, body)
	}
	if resp.Header.Get("Cache-Control") != "private, no-cache" || resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Last-Modified") == "" {
		t.Fatalf("快取標頭:%v", resp.Header)
	}
	if resp, _ := get(e.alice, "o1", "viewer/js/office.js", nil); resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/javascript") {
		t.Fatal(resp.StatusCode, resp.Header)
	}
	// 大的 glb:正確的 Content-Type、支援 Range、用 Last-Modified 回 304
	resp, body = get(e.alice, "o1", "office.glb", nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "model/gltf-binary" || len(body) != 4000 {
		t.Fatal(resp.StatusCode, resp.Header, len(body))
	}
	lm := resp.Header.Get("Last-Modified")
	if resp, body := get(e.alice, "o1", "office.glb", map[string]string{"Range": "bytes=0-3"}); resp.StatusCode != 206 || body != "glb!" {
		t.Fatalf("Range:%d %q", resp.StatusCode, body)
	}
	if resp, _ := get(e.alice, "o1", "office.glb", map[string]string{"If-Modified-Since": lm}); resp.StatusCode != 304 {
		t.Fatalf("If-Modified-Since:%d", resp.StatusCode)
	}
	if resp, _ := get(e.alice, "o1", "places.json", nil); resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatal(resp.StatusCode, resp.Header)
	}
	// 白名單外、路徑穿越、符號連結、不存在的白名單檔案:都不給
	for _, p := range []string{
		"office.blend", "build_office.py", "viewer/js/evil.js", "navgrid.json", "viewer/README.md", "viewer/test/run_tests.mjs",
		"viewer/js/../../office.blend", "..%2foffice.blend", "%2e%2e/%2e%2e/etc/passwd", "viewer/js/..%2f..%2fbuild_office.py",
		"viewer%2fjs%2f..%2f..%2foffice.blend", "../../etc/passwd", "viewer\\js\\office.js", "viewer//index.html", "./places.json",
	} {
		resp, body := get(e.alice, "o1", p, nil)
		if resp.StatusCode == 200 || strings.Contains(body, "secret") || strings.Contains(body, "leak") {
			t.Errorf("%s → %d %q", p, resp.StatusCode, body)
		}
	}
	// 非成員、未登入:檔案也不給(組織隔離)
	if resp, _ := get(e.carol, "o1", "office.glb", nil); resp.StatusCode != 403 && resp.StatusCode != 404 {
		t.Fatalf("非成員:%d", resp.StatusCode)
	}
	if resp, _ := get(nil, "o1", "viewer/", nil); resp.StatusCode != 401 {
		t.Fatalf("未登入:%d", resp.StatusCode)
	}
}

// 沒有 office3d 資料夾:模組照常載入;state 說不可用,命令 503,檔案 404(說明但不含路徑),不影響其他路由
func TestMissingDirDegradesGracefully(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "no-such-office3d")
	setDir(t, gone)
	e := newEnv(t, Options{})
	code, out := e.do(e.alice, "GET", orgPath("o1", "/state"), nil)
	if r := result(t, out); code != 200 || r["available"] != false || r["error"] == nil || strings.Contains(r["error"].(string), gone) {
		t.Fatal(code, out)
	}
	if _, ok := result(t, out)["places"]; ok {
		t.Fatal("不可用時不該有 places")
	}
	code, out = e.do(e.alice, "POST", orgPath("o1", "/command"), map[string]any{"text": "ceo return"})
	if code != 503 || strings.Contains(out["error"].(string), gone) {
		t.Fatal("沒有 office3d 要 503:", code, out)
	}
	resp, err := http.Get(e.srv.URL + orgPath("o1", "/files/viewer/"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	req, _ := http.NewRequest("GET", e.srv.URL+orgPath("o1", "/files/places.json"), nil)
	req.Header.Set("Authorization", "Bearer "+e.alice.Token())
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 404 || !strings.Contains(string(b), "Virtual office") || strings.Contains(string(b), gone) {
		t.Fatalf("沒有 office3d 要 404 並說明(不含路徑):%d %q", resp.StatusCode, b)
	}
	if code, _ := e.do(e.alice, "GET", "/api/orgs/o1/issues", nil); code != 200 {
		t.Fatalf("其他路由不受影響:%d", code)
	}
}

// ---------------------------------------------------------------------- MCP 工具

func rpc(t *testing.T, h http.Handler, auth string, body map[string]any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("HTTP %d %s", w.Code, w.Body.String())
	}
	return m
}

func listTools(t *testing.T, h http.Handler, auth string) map[string]map[string]any {
	t.Helper()
	m := rpc(t, h, auth, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	res, _ := m["result"].(map[string]any)
	if res == nil {
		t.Fatalf("tools/list:%v", m)
	}
	out := map[string]map[string]any{}
	for _, d := range res["tools"].([]any) {
		d := d.(map[string]any)
		out[d["name"].(string)] = d
	}
	return out
}

// callTool 回傳是否為工具錯誤與全部文字
func callTool(t *testing.T, h http.Handler, auth, name string, args map[string]any) (bool, string) {
	t.Helper()
	m := rpc(t, h, auth, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	if e, ok := m["error"].(map[string]any); ok {
		return true, e["message"].(string)
	}
	res := m["result"].(map[string]any)
	var texts []string
	for _, c := range res["content"].([]any) {
		texts = append(texts, c.(map[string]any)["text"].(string))
	}
	isErr, _ := res["isError"].(bool)
	return isErr, strings.Join(texts, "\n")
}

func (e *env) unified(p *model.Principal) http.Handler {
	return mcp.UnifiedEndpoint(mcp.UnifiedEndpointConfig{Resolve: func(*http.Request) (backend.Backend, error) {
		return &backend.Local{Svc: e.svc, P: p}, nil
	}})
}

func (e *env) principal(c *client.Client) *model.Principal {
	e.t.Helper()
	p, err := e.svc.Authenticate(c.Token())
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func TestToolsRestrictionsAndBehavior(t *testing.T) {
	officeDir(t)
	e := newEnv(t, Options{})
	alice := e.principal(e.alice)
	h := e.unified(alice)

	// 完整的 omx 使用者:兩個工具都在
	tools := listTools(t, h, "")
	if tools["office_move"] == nil || tools["office_state"] == nil {
		t.Fatalf("工具清單:%v", tools)
	}
	// OAuth 唯讀授權:只有唯讀的 office_state;office_move 列不到、呼叫不到(寫入型工具只給 omx_ token)
	ro := *alice
	ro.ReadOnly, ro.Via = true, model.ViaOAuth
	hro := e.unified(&ro)
	roTools := listTools(t, hro, "")
	if roTools["office_state"] == nil || roTools["office_move"] != nil {
		t.Fatalf("唯讀授權的工具:%v", roTools)
	}
	if isErr, out := callTool(t, hro, "", "office_move", map[string]any{"org": "o1", "text": "ceo return"}); !isErr {
		t.Fatalf("唯讀授權不能下命令:%s", out)
	}
	if c := e.hub("o1").State(0)["commands"].([]*Command); len(c) != 0 {
		t.Fatal("被擋的呼叫不該留下命令", c)
	}
	// 角色端點不掛模組工具
	if _, err := e.boss.SaveAgent("o1", model.Agent{ID: "cto", Name: "cto", Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.boss.AssignTask("o1", service.TaskInput{AgentID: "cto", Title: "t"}); err != nil {
		t.Fatal(err)
	}
	cl, err := e.boss.ClaimTask("o1", service.ClaimInput{AgentID: "cto"})
	if err != nil || cl.Credential == nil {
		t.Fatal(cl, err)
	}
	agentAuth := "Bearer cto:" + cl.Credential.Secret
	ah := mcp.AgentEndpoint(mcp.AgentEndpointConfig{Svc: e.svc})
	for n := range listTools(t, ah, agentAuth) {
		if n == "office_move" || n == "office_state" {
			t.Errorf("角色端點不該列出 %s", n)
		}
	}
	if isErr, _ := callTool(t, ah, agentAuth, "office_state", map[string]any{}); !isErr {
		t.Error("角色端點呼叫 office_state 要失敗")
	}

	// 組織隔離:alice 不是 o2 的成員,不能對 o2 下命令或讀狀態
	for _, name := range []string{"office_move", "office_state"} {
		args := map[string]any{"org": "o2", "text": "ceo return"}
		if name == "office_state" {
			args = map[string]any{"org": "o2"}
		}
		if isErr, out := callTool(t, h, "", name, args); !isErr {
			t.Errorf("非成員 %s o2 要失敗:%s", name, out)
		}
	}
	if _, ok := registryOf(e.svc).hubs["o2"]; ok {
		t.Fatal("被擋的呼叫不該建 o2 的 Hub")
	}

	// 驗證錯誤是英文
	for _, bad := range []map[string]any{
		{"org": "o1", "action": "goto", "agents": []any{"nobody"}, "target": "meeting"},
		{"org": "o1", "text": "ceo go mars"},
		{"org": "o1", "action": "stop", "agents": []any{"ceo"}, "wait": 999},
	} {
		isErr, msg := callTool(t, h, "", "office_move", bad)
		if !isErr || msg == "" {
			t.Errorf("%v 要失敗:%s", bad, msg)
		}
		for _, r := range msg {
			if r > 0x2000 {
				t.Errorf("錯誤要是英文:%q", msg)
				break
			}
		}
	}
	// 沒有檢視器:no_viewer,wait 也馬上回
	start := time.Now()
	isErr, out := callTool(t, h, "", "office_move", map[string]any{"org": "o1", "text": "engineer go meeting", "wait": 10})
	var mv map[string]any
	if err := json.Unmarshal([]byte(out), &mv); err != nil || isErr {
		t.Fatal(isErr, out)
	}
	if c := mv["commands"].([]any)[0].(map[string]any); c["status"] != StatusNoViewer || mv["finished"] != true || time.Since(start) > 3*time.Second {
		t.Fatal(mv)
	}
	// 有檢視器:wait 等到抵達
	hub := e.hub("o1")
	v, err := hub.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Unsubscribe(v)
	go func() {
		for m := range v.C {
			if m.Event != "command" {
				continue
			}
			hub.Delivered(v, m.CmdID)
			var w struct {
				ID     string `json:"id"`
				Action Action `json:"action"`
			}
			_ = json.Unmarshal(m.Data, &w)
			res := []ReportResult{}
			for _, id := range w.Action.Agents {
				res = append(res, ReportResult{Agent: id, OK: true})
			}
			_, _ = hub.Report(Report{ViewerID: v.ID, Type: "ack", CommandID: w.ID, Results: res})
			time.Sleep(30 * time.Millisecond)
			for _, id := range w.Action.Agents {
				_, _ = hub.Report(Report{ViewerID: v.ID, Type: "arrived", CommandID: w.ID, Agent: id, Arrived: &ArrivedDetail{Where: "meeting"}})
			}
		}
	}()
	isErr, out = callTool(t, h, "", "office_move", map[string]any{"org": "o1", "action": "goto", "agents": []any{"ceo", "engineer"}, "target": "meeting", "wait": 5})
	if err := json.Unmarshal([]byte(out), &mv); err != nil || isErr {
		t.Fatal(isErr, out)
	}
	if c := mv["commands"].([]any)[0].(map[string]any); c["status"] != StatusArrived || mv["finished"] != true || mv["viewers"].(float64) != 1 {
		t.Fatal(mv)
	}
	id := mv["id"].(string)
	// office_state:角色、命令、地點;單一命令;錯誤
	isErr, out = callTool(t, h, "", "office_state", map[string]any{"org": "o1"})
	var st map[string]any
	if err := json.Unmarshal([]byte(out), &st); err != nil || isErr {
		t.Fatal(isErr, out)
	}
	if st["viewerCount"].(float64) != 1 || len(st["places"].([]any)) != 5 || len(st["agents"].([]any)) != 3 {
		t.Fatal(st)
	}
	isErr, out = callTool(t, h, "", "office_state", map[string]any{"org": "o1", "command": id})
	var one map[string]any
	if err := json.Unmarshal([]byte(out), &one); err != nil || isErr || one["id"] != id || one["status"] != StatusArrived {
		t.Fatal(isErr, out)
	}
	if isErr, msg := callTool(t, h, "", "office_state", map[string]any{"org": "o1", "command": "oc-x"}); !isErr || !strings.Contains(msg, "Command oc-x not found") {
		t.Fatal(isErr, msg)
	}
	if isErr, _ := callTool(t, h, "", "office_state", map[string]any{"org": "o1", "limit": 0}); !isErr {
		t.Fatal("limit 0 要錯")
	}
	// o2 的 Hub 完全沒被碰到(carol 讀得到自己組織的、看不到 o1 的命令)
	hc := e.unified(e.principal(e.carol))
	isErr, out = callTool(t, hc, "", "office_state", map[string]any{"org": "o2"})
	var st2 map[string]any
	if err := json.Unmarshal([]byte(out), &st2); err != nil || isErr || len(st2["commands"].([]any)) != 0 || st2["viewerCount"].(float64) != 0 {
		t.Fatal(isErr, out)
	}
	if isErr, _ := callTool(t, hc, "", "office_state", map[string]any{"org": "o2", "command": id}); !isErr {
		t.Fatal("o1 的命令 id 在 o2 查不到")
	}
}

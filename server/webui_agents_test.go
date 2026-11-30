package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// 虛擬角色與任務(AI 自動化的角色、派發、需要處理):畫面用的路由開放給瀏覽器 cookie,權限照核心(成員讀、管理員寫);
// 領取、憑證、worker 等路由預設拒絕;所有回應不快取、沒有憑證

const agentsBase = "/api/orgs/o/agents"
const tasksBase = "/api/orgs/o/agent-tasks"

// agentFixture boss(組織管理員)、amy(成員)、zed(別組織)的 cookie;org o 有 bot、helper 兩個角色
type agentFixture struct {
	o              *oaHTTP
	boss, amy, zed string
	t              *testing.T
}

func newAgentFixture(t *testing.T) *agentFixture {
	o, f := newWebUI(t)
	x := &agentFixture{o: o, t: t, boss: webSessionFor(t, o, f, "ev-1", "boss@x"), amy: webSessionFor(t, o, f, "ev-2", "amy@x"), zed: webSessionFor(t, o, f, "ev-3", "zed@x")}
	for _, a := range []string{`{"id":"bot","name":"小幫手","role":"助理","instructions":"整理文件","color":"blue"}`, `{"id":"helper","name":"二號","role":"備援"}`} {
		x.ok(x.boss, "POST", agentsBase, a)
	}
	return x
}

// ok 成功(200)的回應:不快取、沒有憑證;回傳 JSON
func (x *agentFixture) ok(cookie, method, path, body string) map[string]any {
	x.t.Helper()
	w := browser(x.o, cookie, method, path, body)
	wantCode(x.t, w, 200, method+" "+path)
	x.clean(w, method+" "+path)
	return jsonBody(x.t, w)
}

func (x *agentFixture) clean(w *httptest.ResponseRecorder, what string) {
	x.t.Helper()
	noCredentials(x.t, w, what)
	if w.Header().Get("Cache-Control") != "no-store" {
		x.t.Fatalf("%s:要 no-store", what)
	}
}

// denied 成員與別組織的成員都被核心拒絕(403),而且不是「網頁版的登入不能做這個操作」(路由要開放)
func (x *agentFixture) denied(method, path, body, what string) {
	x.t.Helper()
	for name, c := range map[string]string{"成員": x.amy, "別組織的成員": x.zed} {
		w := browser(x.o, c, method, path, body)
		wantCode(x.t, w, 403, name+" "+what)
		if strings.Contains(w.Body.String(), "網頁版的登入不能做這個操作") {
			x.t.Fatalf("%s %s:路由要開放,拒絕要來自核心:%s", name, what, w.Body.String())
		}
		x.clean(w, name+" "+what)
	}
}

func (x *agentFixture) newTask(title string) string {
	return x.ok(x.boss, "POST", tasksBase, `{"agentId":"bot","title":"`+title+`","instructions":"做事","priority":"high"}`)["result"].(map[string]any)["id"].(string)
}

func TestWebAgentsReadAndAdminWrites(t *testing.T) {
	x := newAgentFixture(t)
	// 讀:成員讀得到,別組織 403,沒登入 401
	for _, p := range []string{agentsBase, tasksBase, tasksBase + "?status=open"} {
		x.ok(x.amy, "GET", p, "")
		wantCode(t, browser(x.o, x.zed, "GET", p, ""), 403, "別組織讀 "+p)
		wantCode(t, x.o.do("GET", p, ""), 401, "沒登入 "+p)
	}
	// 管理員寫:新增、修改(整筆)、例行任務;成員與別組織 403
	x.denied("POST", agentsBase, `{"name":"x"}`, "新增角色")
	upd := `{"id":"bot","name":"小幫手","role":"助理","instructions":"整理文件","color":"blue","active":true,"routines":[{"id":"r1","title":"每日","instructions":"看一下","kind":"daily","hour":9,"minute":0,"weekday":2,"everyHours":6,"priority":"normal","enabled":true}],"docAccess":{}}`
	x.denied("POST", agentsBase, upd, "修改角色")
	if r := x.ok(x.boss, "POST", agentsBase, upd)["result"].(map[string]any); len(r["routines"].([]any)) != 1 {
		t.Fatalf("修改角色:%v", r)
	}
	x.denied("POST", agentsBase+"/bot/routines/r1/run", `{}`, "排例行任務")
	run := x.ok(x.boss, "POST", agentsBase+"/bot/routines/r1/run", `{"author":"someone@x"}`)["result"].(map[string]any)
	if run["createdBy"] != "boss@x" || run["status"] != "queued" { // 署名參數對瀏覽器無效(伺服器管理員在瀏覽器裡當一般成員)
		t.Fatalf("例行任務:%v", run)
	}
	wantCode(t, browser(x.o, x.boss, "POST", agentsBase+"/bot/routines/nope/run", `{}`), 404, "不存在的例行任務")
	wantCode(t, browser(x.o, x.boss, "POST", "/api/orgs/o2/agents", `{"name":"x"}`), 403, "伺服器管理員在別組織不是管理員")
	wantCode(t, browser(x.o, x.boss, "POST", agentsBase, `{"name":""}`), 400, "沒有名稱")

	// CSRF:缺標頭與別的來源都 403
	c := tSessionCookie + "=" + x.boss
	wantCode(t, x.o.do("POST", agentsBase, upd, "Cookie", c), 403, "缺 CSRF")
	wantCode(t, x.o.do("POST", tasksBase+"/T-1/cancel", "", "Cookie", c, "X-Omixor-CSRF", "1", "Origin", "https://evil.test"), 403, "別的來源")
}

func TestWebAgentTasks(t *testing.T) {
	x := newAgentFixture(t)
	// 派任務:管理員派給任何角色;成員要組織鏈有 user → agent 的邊,沒有 403(核心判斷);別組織 403
	body := `{"agentId":"bot","title":"整理","instructions":"請做","priority":"high","issue":"","author":"someone@x","links":["x"]}`
	for name, c := range map[string]string{"成員": x.amy, "別組織的成員": x.zed} {
		w := browser(x.o, c, "POST", tasksBase, body)
		wantCode(t, w, 403, name+"派任務")
		x.clean(w, name+"派任務")
	}
	id := x.newTask("管理員派的")
	x.ok(x.boss, "POST", "/api/orgs/o/chain", `{"edges":[{"from":"user:amy@x","to":"agent:bot","label":"請協助"}]}`)
	mine := x.ok(x.amy, "POST", tasksBase, body)["result"].(map[string]any)
	if mine["createdBy"] != "amy@x" || !strings.Contains(mine["instructions"].(string), "請協助") || mine["agentId"] != "bot" {
		t.Fatalf("成員依鏈派任務:%v", mine) // 署名是本人、說明開頭帶邊的 label
	}
	wantCode(t, browser(x.o, x.amy, "POST", tasksBase, `{"agentId":"helper","title":"沒有邊"}`), 403, "成員派給沒有邊的角色")
	wantCode(t, browser(x.o, x.boss, "POST", tasksBase, `{"agentId":"bot","title":"  "}`), 400, "沒有標題")
	wantCode(t, browser(x.o, x.boss, "POST", tasksBase, `{"agentId":"nope","title":"x"}`), 404, "沒有這個角色")

	// 清單:成員讀得到;取消、退回待領取:管理員才行
	list := x.ok(x.amy, "GET", tasksBase+"?status=open", "")["result"].([]any)
	if len(list) != 2 {
		t.Fatalf("未完成任務:%v", list)
	}
	x.denied("POST", tasksBase+"/"+id+"/cancel", "", "取消")
	if r := x.ok(x.boss, "POST", tasksBase+"/"+id+"/cancel", "")["result"].(map[string]any); r["status"] != "canceled" {
		t.Fatalf("取消:%v", r)
	}
	wantCode(t, browser(x.o, x.boss, "POST", tasksBase+"/"+id+"/cancel", ""), 409, "重複取消")
	x.denied("POST", tasksBase+"/"+id+"/requeue", "", "重新排入")
	if r := x.ok(x.boss, "POST", tasksBase+"/"+id+"/requeue", "")["result"].(map[string]any); r["status"] != "queued" {
		t.Fatalf("重新排入:%v", r)
	}

	// 回覆需要協助的任務:只有 blocked 的能回覆;回覆以本人署名記成備註、任務退回待領取
	x.denied("POST", tasksBase+"/"+id+"/reply", `{"text":"請這樣做"}`, "回覆")
	wantCode(t, browser(x.o, x.boss, "POST", tasksBase+"/"+id+"/reply", `{"text":"請這樣做"}`), 409, "不是需要協助")
	tk, err := x.o.svc.Store.GetAgentTask("o", id)
	if err != nil {
		t.Fatal(err)
	}
	tk.Status = "blocked"
	if err := x.o.svc.Store.UpdateAgentTask("o", *tk); err != nil {
		t.Fatal(err)
	}
	wantCode(t, browser(x.o, x.boss, "POST", tasksBase+"/"+id+"/reply", `{"text":"  "}`), 400, "空回覆")
	r := x.ok(x.boss, "POST", tasksBase+"/"+id+"/reply", `{"text":"請這樣做"}`)["result"].(map[string]any)
	notes := r["notes"].([]any)
	if r["status"] != "queued" || len(notes) != 1 || notes[0].(map[string]any)["author"] != "boss@x" {
		t.Fatalf("回覆:%v", r)
	}

	// 轉移任務(不刪角色):管理員;成員 403
	x.denied("POST", tasksBase+"/transfer", `{"from":"bot","to":"helper","scope":"open"}`, "轉移")
	tr := x.ok(x.boss, "POST", tasksBase+"/transfer", `{"from":"bot","to":"helper","scope":"open"}`)["result"].(map[string]any)
	if tr["total"] != float64(2) {
		t.Fatalf("轉移:%v", tr)
	}
	wantCode(t, browser(x.o, x.boss, "POST", tasksBase+"/transfer", `{"from":"bot","to":"bot"}`), 400, "轉給自己")

	// 刪角色:名下有任務 409 帶 code 與 taskCounts;帶 transferTo 轉移後刪除
	x.denied("POST", agentsBase+"/helper/delete", `{}`, "刪角色")
	w := browser(x.o, x.boss, "POST", agentsBase+"/helper/delete", `{}`)
	wantCode(t, w, 409, "名下有任務")
	if j := jsonBody(t, w); j["code"] != "agentHasTasks" || j["taskCounts"] == nil {
		t.Fatalf("409 要帶 code 與 taskCounts:%s", w.Body.String())
	}
	x.ok(x.boss, "POST", agentsBase+"/helper/delete", `{"transferTo":"bot"}`)
	if l := x.ok(x.amy, "GET", agentsBase, "")["result"].([]any); len(l) != 1 {
		t.Fatalf("刪除後的角色:%v", l)
	}
}

// 會發出角色憑證、領取驗證碼或批次匯入的路由,瀏覽器 cookie 一律 403(就算是組織管理員、有 CSRF 標頭)
func TestWebAgentCredentialRoutesClosed(t *testing.T) {
	x := newAgentFixture(t)
	id := x.newTask("領取測試")
	for _, r := range [][3]string{
		{"POST", tasksBase + "/claim", `{"agentId":"bot"}`}, {"POST", tasksBase + "/claim-next", `{}`}, {"POST", tasksBase + "/" + id + "/claim", `{}`},
		{"POST", tasksBase + "/" + id + "/release", `{}`}, {"POST", tasksBase + "/" + id + "/report", `{"status":"done"}`},
		{"POST", tasksBase + "/" + id + "/worker/report", `{"code":"c"}`}, {"POST", tasksBase + "/" + id + "/worker/comment", `{"code":"c"}`},
		{"POST", "/api/orgs/o/agents-import", `{"agents":[],"tasks":[]}`},
		{"GET", agentsBase + "/bot", ""}, {"GET", agentsBase + "/bot/tools", ""}, {"GET", tasksBase + "/" + id, ""},
		{"POST", tasksBase + "/delegate", `{}`},
	} {
		for name, c := range map[string]string{"組織管理員": x.boss, "成員": x.amy} {
			w := browser(x.o, c, r[0], r[1], r[2])
			wantCode(t, w, 403, name+" "+r[0]+" "+r[1])
			if !strings.Contains(w.Body.String(), "網頁版的登入不能做這個操作") {
				t.Fatalf("%s %s:要是網頁版的限制:%s", name, r[1], w.Body.String())
			}
		}
	}
	// omx_ token(CLI)的領取照舊(回應帶憑證)
	w := x.o.do("POST", tasksBase+"/"+id+"/claim", `{"agentId":"bot"}`, "Authorization", "Bearer omx_mac")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "credential") {
		t.Fatalf("Bearer 領取照舊:%d %s", w.Code, w.Body.String())
	}
	// 領取後任務的清單與單筆回應(瀏覽器能讀的)沒有憑證
	w = browser(x.o, x.amy, "GET", tasksBase+"?status=all", "")
	wantCode(t, w, 200, "領取後的清單")
	noCredentials(t, w, "領取後的清單")
}

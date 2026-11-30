package facebook_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/api/apitest"
	"omixor-core/model"
)

// pubPath 草稿的發佈路由
func pubPath(id string) string { return o1 + "drafts/" + id + "/publish" }

func (e *env) feedPosts() []fbReq { return e.fg.find("POST", "/feed") }

func (e *env) audits() []model.AuditEntry {
	e.t.Helper()
	l, err := e.pg.ListAudit(500)
	if err != nil {
		e.t.Fatal(err)
	}
	return l
}

func (e *env) inHours(h int) string {
	return e.svc.NowTime().Time.Add(time.Duration(h) * time.Hour).UTC().Format(time.RFC3339)
}

func TestPublishRequiresAdminAndConfirm(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"Hello world","link":"https://example.com/a"}`)["id"].(string)

	// 成員:403(有沒有 confirm 都一樣);非成員 403
	for _, body := range []string{`{"confirm":true}`, `{}`} {
		code, out := e.browser(alice, "POST", pubPath(id), body)
		e.want(403, code, out, "成員發佈")
	}
	code, out := e.browser(e.login("evo-carol"), "POST", pubPath(id), `{"confirm":true}`)
	e.want(403, code, out, "非成員發佈")
	// 管理員沒有 confirm:400
	for _, body := range []string{``, `{}`, `{"confirm":false}`, `{"when":"` + e.inHours(2) + `"}`} {
		code, out = e.browser(boss, "POST", pubPath(id), body)
		e.want(400, code, out, "沒有 confirm "+body)
		if !strings.Contains(out, "confirm") {
			t.Fatalf("要說明 confirm:%s", out)
		}
	}
	if len(e.feedPosts()) != 0 || len(e.fg.find("POST", "/photos")) != 0 {
		t.Fatal("沒放行不該呼叫 Graph 的發佈")
	}
	if g := getOK(t, e, boss, "drafts/"+id); g["state"] != "draft" || g["error"] != "" {
		t.Fatalf("%v", g)
	}
}

func TestPublishNow(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"Hello world","link":"https://example.com/a"}`)["id"].(string)

	code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.want(200, code, out, "發佈")
	r := result(t, out)
	d := r["draft"].(map[string]any)
	reqs := e.feedPosts()
	if len(reqs) != 1 {
		t.Fatalf("要一次 feed:%d", len(reqs))
	}
	q := reqs[0]
	if !strings.HasSuffix(q.Path, "/v24.0/"+pageA+"/feed") || q.Auth != "Bearer "+tokA || q.Form.Get("message") != "Hello world" || q.Form.Get("link") != "https://example.com/a" ||
		q.Form.Get("published") != "" || q.Form.Get("scheduled_publish_time") != "" || q.Query.Get("access_token") != "" || strings.Contains(q.Raw, tokA) {
		t.Fatalf("立刻發佈的請求:%+v", q)
	}
	if r["scheduled"] != false || d["state"] != "published" || d["graphPostId"] != r["graphPostId"] || !strings.HasPrefix(d["graphPostId"].(string), pageA+"_") ||
		!strings.Contains(d["publishedBy"].(string), "boss") || d["publishedAt"] == nil || d["error"] != "" {
		t.Fatalf("%v", r)
	}
	// 發佈過的不能再發、不能再改、也不能被成員刪掉以外的方式...(刪除是紀錄的整理,允許)
	code, out = e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.want(409, code, out, "重複發佈")
	if len(e.feedPosts()) != 1 {
		t.Fatal("重複發佈不該再呼叫 Graph")
	}
	code, out = e.as(alice, "POST", o1+"drafts", `{"id":"`+id+`","message":"edit"}`)
	e.want(409, code, out, "已發佈的草稿不能改")
	// 稽核
	var found bool
	for _, a := range e.audits() {
		if a.Action == "integration.facebook.publish" {
			found = true
			b, _ := json.Marshal(a.Detail)
			noSecrets(t, "稽核", string(b))
			if a.Detail["draft"] != id || a.Detail["graphPostId"] != d["graphPostId"] || a.Org != "o1" || a.Email != "Boss@Example.com" && a.Email != "boss@example.com" {
				t.Fatalf("稽核內容:%+v", a)
			}
		}
	}
	if !found {
		t.Fatal("要有稽核 integration.facebook.publish")
	}
	// 草稿清單看得到發佈結果
	if l := getOK(t, e, alice, "drafts?state=published"); l["total"] != 1.0 {
		t.Fatalf("%v", l)
	}
}

func TestPublishScheduleRules(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"later"}`)["id"].(string)
	now := e.svc.NowTime().Time
	bad := map[string]string{
		"9 分鐘": now.Add(9 * time.Minute).UTC().Format(time.RFC3339),
		"過去":   now.Add(-time.Hour).UTC().Format(time.RFC3339),
		"76 天": now.Add(76 * 24 * time.Hour).UTC().Format(time.RFC3339),
		"格式不對": "明天晚上",
		"只有日期": "2026-12-01",
	}
	for name, when := range bad {
		code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true,"when":`+mustJSON(when)+`}`)
		e.want(400, code, out, "排程時間 "+name)
	}
	if len(e.feedPosts()) != 0 {
		t.Fatal("時間不合規則不該呼叫 Graph")
	}
	// 邊界內:11 分鐘、74 天都可以(各用一份草稿)
	for _, d := range []time.Duration{11 * time.Minute, 74 * 24 * time.Hour} {
		did := e.saveDraft(alice, `{"message":"edge"}`)["id"].(string)
		when := now.Add(d).UTC().Format(time.RFC3339)
		code, out := e.browser(boss, "POST", pubPath(did), `{"confirm":true,"when":`+mustJSON(when)+`}`)
		e.want(200, code, out, "邊界 "+d.String())
	}

	// 排程:published=false 與 scheduled_publish_time(epoch 秒)交給 Facebook;草稿變 scheduled,時間記下來
	when := now.Add(2 * time.Hour).UTC().Truncate(time.Second)
	code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true,"when":"`+when.Format(time.RFC3339)+`"}`)
	e.want(200, code, out, "排程")
	r := result(t, out)
	d := r["draft"].(map[string]any)
	q := e.feedPosts()[2]
	if q.Form.Get("published") != "false" || q.Form.Get("scheduled_publish_time") != strconv.FormatInt(when.Unix(), 10) || q.Form.Get("message") != "later" {
		t.Fatalf("排程請求:%+v", q.Form)
	}
	if r["scheduled"] != true || d["state"] != "scheduled" || d["scheduledAt"] != when.Format(time.RFC3339) || d["publishedAt"] != nil || d["graphPostId"] == "" {
		t.Fatalf("%v", r)
	}
	// 排程中的草稿不能改、不能刪、不能再發
	code, out = e.as(alice, "POST", o1+"drafts", `{"id":"`+id+`","message":"x"}`)
	e.want(409, code, out, "排程中不能改")
	code, out = e.as(boss, "POST", o1+"drafts/"+id+"/delete", "")
	e.want(409, code, out, "排程中不能刪")
	code, out = e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.want(409, code, out, "排程中不能再發")
}

func TestPublishWithImageUploadsPhotoThenFeed(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	img := e.attach(alice, pngBytes)
	id := e.saveDraft(alice, `{"message":"pic caption","link":"https://example.com/p","imageAttachment":"`+img+`","pageId":"`+pageB+`"}`)["id"].(string)

	code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true,"when":`+mustJSON(e.inHours(3))+`}`)
	e.want(200, code, out, "發佈圖片貼文")
	photos, feeds := e.fg.find("POST", "/photos"), e.feedPosts()
	if len(photos) != 1 || len(feeds) != 1 {
		t.Fatalf("要先上傳一張照片再發 feed:%d %d", len(photos), len(feeds))
	}
	p := photos[0]
	if !strings.HasPrefix(p.CType, "multipart/form-data") || !strings.HasSuffix(p.Path, "/"+pageB+"/photos") || p.Auth != "Bearer "+tokB ||
		string(p.File) != string(pngBytes) || p.FileMeta != "image/png" || p.FileName != "image.png" || p.Form.Get("published") != "false" {
		t.Fatalf("照片請求:%+v", p)
	}
	if strings.Contains(p.Raw, tokB) || p.Query.Get("access_token") != "" || p.Form.Get("access_token") != "" {
		t.Fatal("權杖只能在標頭")
	}
	f := feeds[0]
	var media map[string]string
	if err := json.Unmarshal([]byte(f.Form.Get("attached_media[0]")), &media); err != nil || media["media_fbid"] != "photo1" {
		t.Fatalf("attached_media:%+v", f.Form)
	}
	if f.Form.Get("message") != "pic caption\n\nhttps://example.com/p" || f.Form.Get("link") != "" || f.Form.Get("published") != "false" || f.Form.Get("scheduled_publish_time") == "" || f.Auth != "Bearer "+tokB {
		t.Fatalf("feed:%+v", f.Form)
	}
	if e.fg.reqs[len(e.fg.reqs)-1].Path != f.Path && len(e.fg.find("DELETE", "")) != 0 {
		t.Fatal("成功不該刪照片")
	}
}

func TestPublishGraphErrorKeepsDraft(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	img := e.attach(alice, pngBytes)
	id := e.saveDraft(alice, `{"message":"will fail","imageAttachment":"`+img+`"}`)["id"].(string)

	e.fg.feedFail = "Duplicate status message"
	code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.want(502, code, out, "Graph 錯誤")
	if !strings.Contains(out, "Duplicate status message") || !strings.Contains(out, "code 368") {
		t.Fatalf("要帶上 Graph 的說明:%s", out)
	}
	if !strings.Contains(out, "[masked]") && !strings.Contains(out, "[redacted]") {
		t.Fatalf("Graph 說明夾帶的權杖要遮掉:%s", out)
	}
	// 第二步失敗:盡力刪掉那張未發佈的照片
	if del := e.fg.find("DELETE", "/photo1"); len(del) != 1 || del[0].Auth != "Bearer "+tokA {
		t.Fatalf("要清掉未發佈的照片:%+v", del)
	}
	g := getOK(t, e, alice, "drafts/"+id)
	if g["state"] != "draft" || !strings.Contains(g["error"].(string), "Duplicate status message") || g["graphPostId"] != "" || g["publishedAt"] != nil {
		t.Fatalf("草稿維持 draft 並記錄原因:%v", g)
	}
	b, _ := json.Marshal(g)
	noSecrets(t, "草稿", string(b))
	// 修改內容後錯誤清掉;排除原因後可以再發
	e.fg.feedFail = ""
	g = e.saveDraft(alice, `{"id":"`+id+`","message":"fixed"}`)
	if g["error"] != "" {
		t.Fatalf("改過內容,舊錯誤要清掉:%v", g)
	}
	code, out = e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.want(200, code, out, "重試成功")
	if d := result(t, out)["draft"].(map[string]any); d["state"] != "published" || d["error"] != "" {
		t.Fatalf("%v", d)
	}
	// 沒發出去的失敗不寫發佈稽核
	n := 0
	for _, a := range e.audits() {
		if a.Action == "integration.facebook.publish" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("只有成功那次有發佈稽核:%d", n)
	}
}

// 只有網頁登入能對 Facebook 寫入:omx_ token 就算是組織管理員、帶了 confirm 也 403(發佈、排程、取消排程),OAuth 與角色也不行
func TestPublishOnlyFromWebLogin(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"only humans"}`)["id"].(string)
	scheduled := e.saveDraft(alice, `{"message":"already scheduled"}`)["id"].(string)
	code, out := e.browser(boss, "POST", pubPath(scheduled), `{"confirm":true,"when":`+mustJSON(e.inHours(2))+`}`)
	e.want(200, code, out, "網頁登入排程")
	post := result(t, out)["graphPostId"].(string)
	others := []string{"omxo_0123456789abcdef", e.agentCredential(boss), ""} // OAuth、角色憑證、沒登入
	writes := func() int { return len(e.fg.find("POST", "")) + len(e.fg.find("DELETE", "")) }
	before := writes()

	for what, req := range map[string][2]string{
		"立即發佈": {pubPath(id), `{"confirm":true}`},
		"排程":   {pubPath(id), `{"confirm":true,"when":` + mustJSON(e.inHours(3)) + `}`},
		"取消排程": {o1 + "scheduled/" + post + "/cancel", `{"confirm":true,"page":"` + pageA + `"}`},
	} {
		code, out = e.as(boss, "POST", req[0], req[1])
		e.want(403, code, out, "管理員的 omx_ token "+what)
		if !strings.Contains(out, "web UI") {
			t.Fatalf("要說明只能在網頁上做:%s", out)
		}
		for _, auth := range others {
			if code, out := e.call(auth, "POST", req[0], req[1]); code != 401 && code != 403 {
				t.Fatalf("%s:非網頁登入要 401 或 403:%d %s", what, code, out)
			}
		}
	}
	if n := writes(); n != before {
		t.Fatalf("被拒的請求不該寫到 Graph:%d → %d", before, n)
	}
	if g := getOK(t, e, alice, "drafts/"+scheduled); g["state"] != "scheduled" {
		t.Fatalf("排程不該被取消:%v", g)
	}
}

// holdFeed 讓下一次 POST feed 停住:entered 收到訊號表示 Graph 已經收到請求,呼叫 release 才回應
func (e *env) holdFeed() (entered <-chan struct{}, release func()) {
	in, out := make(chan struct{}, 1), make(chan struct{})
	e.fg.onFeed = func() { in <- struct{}{}; <-out }
	var once sync.Once
	release = func() { once.Do(func() { close(out) }) }
	e.t.Cleanup(release)
	return in, release
}

// 正在發佈的草稿不能同時再發一次;呼叫端中途斷線,Facebook 收下的貼文仍要記回草稿(不能留著讓人重發)
func TestPublishOnceEvenIfCallerLeaves(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"only once"}`)["id"].(string)
	entered, release := e.holdFeed()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := apitest.BrowserRequest(t, e.srv.URL, apitest.WebToken(t, e.svc, boss.Token()), "POST", pubPath(id), `{"confirm":true}`).WithContext(ctx)
	gone := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		gone <- err
	}()
	<-entered
	code, out := e.browser(boss, "POST", pubPath(strings.ToUpper(id)), `{"confirm":true}`)
	e.want(409, code, out, "發佈中再發")
	cancel()
	if err := <-gone; err == nil {
		t.Fatal("呼叫端應該已經斷線")
	}
	time.Sleep(100 * time.Millisecond) // 讓伺服器發現連線斷了
	release()

	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if g := getOK(t, e, alice, "drafts/"+id); g["state"] == "published" && g["graphPostId"] != "" {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("斷線後草稿要記為已發佈:%v", g)
		}
	}
	if n := len(e.feedPosts()); n != 1 {
		t.Fatalf("只能發一次:%d", n)
	}
}

func TestPublishPageMustBeManaged(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"x","pageId":"`+pageA+`"}`)["id"].(string)
	// 草稿存好之後,管理清單改成只剩 B:草稿的專頁不在管理中,不能發
	code, out := e.as(boss, "POST", o1+"settings", `{"pages":[{"id":"`+pageB+`"}]}`)
	e.want(200, code, out, "改管理清單")
	code, out = e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.want(409, code, out, "專頁不在管理中")
	if len(e.feedPosts()) != 0 {
		t.Fatal("不該呼叫 Graph")
	}
	// 草稿是空的也不能發(資料庫裡被改成空的情況由 service 擋;這裡確認不存在的草稿 404)
	code, out = e.browser(boss, "POST", pubPath("00000000-0000-4000-8000-000000000000"), `{"confirm":true}`)
	e.want(404, code, out, "不存在的草稿")
}

func TestCancelScheduled(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"to cancel","proposedTime":"2030-01-01T00:00:00Z"}`)["id"].(string)
	code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true,"when":`+mustJSON(e.inHours(5))+`}`)
	e.want(200, code, out, "排程")
	post := result(t, out)["graphPostId"].(string)
	cancel := o1 + "scheduled/" + post + "/cancel"

	// 權限:成員 403、沒有 confirm 400、沒有專頁 400、專頁不符 400
	code, out = e.browser(alice, "POST", cancel, `{"confirm":true,"page":"`+pageA+`"}`)
	e.want(403, code, out, "成員取消")
	code, out = e.browser(boss, "POST", cancel, `{"page":"`+pageA+`"}`)
	e.want(400, code, out, "沒有 confirm")
	code, out = e.browser(boss, "POST", cancel, `{"confirm":true}`)
	e.want(400, code, out, "沒有專頁")
	code, out = e.browser(boss, "POST", cancel, `{"confirm":true,"page":"`+pageB+`"}`)
	e.want(400, code, out, "專頁不符")
	code, out = e.browser(boss, "POST", cancel, `{"confirm":true,"page":"999"}`)
	e.want(400, code, out, "不在管理中的專頁")
	code, out = e.browser(boss, "POST", o1+"scheduled/..%2Fx/cancel", `{"confirm":true,"page":"`+pageA+`"}`)
	if code != 404 && code != 400 {
		t.Fatalf("壞的貼文 id:%d %s", code, out)
	}
	if len(e.fg.find("DELETE", "")) != 0 {
		t.Fatal("被拒絕的取消不該呼叫 Graph 刪除")
	}
	// 已經發佈的貼文不能用取消排程刪掉
	e.fg.published[post] = true
	code, out = e.browser(boss, "POST", cancel, `{"confirm":true,"page":"`+pageA+`"}`)
	e.want(409, code, out, "已發佈")
	if len(e.fg.find("DELETE", "")) != 0 {
		t.Fatal("已發佈的貼文不能刪")
	}
	e.fg.published[post] = false

	// 成功:先查、再刪(權杖在標頭);草稿回到 draft,清掉排程
	code, out = e.browser(boss, "POST", cancel, `{"confirm":true,"page":"`+pageA+`"}`)
	e.want(200, code, out, "取消排程")
	del := e.fg.find("DELETE", "/"+post)
	if len(del) != 1 || del[0].Auth != "Bearer "+tokA || !strings.HasPrefix(del[0].Path, "/v24.0/") {
		t.Fatalf("刪除請求:%+v", del)
	}
	g := getOK(t, e, alice, "drafts/"+id)
	if g["state"] != "draft" || g["graphPostId"] != "" || g["scheduledAt"] != nil || g["publishedAt"] != nil {
		t.Fatalf("草稿回到 draft:%v", g)
	}
	var found bool
	for _, a := range e.audits() {
		found = found || a.Action == "integration.facebook.cancel" && a.Detail["graphPostId"] == post
	}
	if !found {
		t.Fatal("要有取消排程的稽核")
	}
	// 排程中的列表快取作廢:重新讀 Graph(而不是回舊的)
	before := len(e.fg.find("GET", "/scheduled_posts"))
	getOK(t, e, alice, "scheduled?page="+pageA)
	getOK(t, e, alice, "scheduled?page="+pageA)
	if n := len(e.fg.find("GET", "/scheduled_posts")); n != before+1 {
		t.Fatalf("取消後快取要作廢:%d → %d", before, n)
	}
}

func TestPublishWebQuery(t *testing.T) {
	// 發佈請求不把任何東西放進網址 query
	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"x"}`)["id"].(string)
	code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.want(200, code, out, "發佈")
	for _, r := range e.fg.all() {
		if _, err := url.ParseQuery(r.Query.Encode()); err != nil || r.Query.Get("access_token") != "" {
			t.Fatalf("%+v", r)
		}
	}
}

// 失敗與被拒的路徑也不能把權杖寫進 log(標準 log 與 slog 都收進來檢查)
func TestNoSecretsInLogs(t *testing.T) {
	var buf bytes.Buffer
	prevW, prevF := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	prevS := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { log.SetOutput(prevW); log.SetFlags(prevF); slog.SetDefault(prevS) })

	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"x"}`)["id"].(string)
	e.fg.feedFail = "boom"
	e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.fg.feedFail = ""
	e.fg.bad[pageA] = true
	e.as(alice, "GET", o1+"posts?page="+pageA, "")
	e.as(boss, "POST", credP, `{"serviceAccountJson":`+mustJSON(pagesJSON)+`}`)
	e.fg.set(500, nil, `{"error":{"message":"`+tokA+`"}}`)
	e.as(alice, "GET", o1+"pages", "")
	for _, s := range secrets {
		if strings.Contains(buf.String(), s) {
			t.Fatalf("log 含有權杖:%s", buf.String())
		}
	}
}

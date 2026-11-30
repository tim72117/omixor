package facebook_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"omixor-core/client"
)

// pngBytes 看內容判斷成 PNG 的最小資料(核心只看檔頭)
var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), []byte("not-a-real-image-but-sniffs-as-png")...)

func (e *env) attach(c *client.Client, data []byte) string {
	e.t.Helper()
	id, err := e.svc.SaveAttachment(e.principal(c), "o1", data)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) saveDraft(c *client.Client, body string) map[string]any {
	e.t.Helper()
	code, out := e.as(c, "POST", o1+"drafts", body)
	e.want(200, code, out, "存草稿 "+body)
	return result(e.t, out)
}

func TestDraftsCrudAuthz(t *testing.T) {
	e, boss, alice := newEnv(t)
	bob, carol := e.login("evo-bob"), e.login("evo-carol")

	// 沒憑證:不知道有哪些專頁,不能存
	code, out := e.as(alice, "POST", o1+"drafts", `{"message":"x"}`)
	e.want(409, code, out, "沒憑證")
	e.setup(boss)

	d := e.saveDraft(alice, `{"message":"hi","link":"https://example.com/x","proposedTime":"2026-12-01T10:00:00+08:00","source":"doc:DOC-3"}`)
	id := d["id"].(string)
	if len(id) != 36 || d["pageId"] != pageA || d["state"] != "draft" || d["message"] != "hi" || d["link"] != "https://example.com/x" || d["source"] != "doc:DOC-3" ||
		d["scheduledAt"] != "2026-12-01T02:00:00Z" || !strings.Contains(d["createdBy"].(string), "alice") || d["error"] != "" || d["pageName"] == "" {
		t.Fatalf("%v", d)
	}
	// 任何成員都能改(bob 改 alice 的草稿);沒給的欄位不動,空字串清掉
	d = e.saveDraft(bob, `{"id":"`+id+`","message":"hi2","pageId":"`+pageB+`","link":""}`)
	if d["id"] != id || d["message"] != "hi2" || d["pageId"] != pageB || d["link"] != "" || d["source"] != "doc:DOC-3" || !strings.Contains(d["createdBy"].(string), "alice") {
		t.Fatalf("%v", d)
	}
	// 用名稱選專頁
	getOK(t, e, alice, "pages")
	if d = e.saveDraft(alice, `{"id":"`+id+`","page":"page 111"}`); d["pageId"] != pageA {
		t.Fatalf("%v", d)
	}

	// 非成員:讀寫都 403
	for _, c := range []struct{ m, p, b string }{{"GET", "drafts", ""}, {"GET", "drafts/" + id, ""}, {"POST", "drafts", `{"message":"x"}`}, {"POST", "drafts/" + id + "/delete", ""}} {
		code, out = e.as(carol, c.m, o1+c.p, c.b)
		e.want(403, code, out, "非成員 "+c.m+" "+c.p)
	}
	// 格式錯誤
	for name, body := range map[string]string{
		"空草稿":        `{}`,
		"只有空白":       `{"message":"  \n "}`,
		"javascript": `{"message":"x","link":"javascript:alert(1)"}`,
		"ftp":        `{"message":"x","link":"ftp://x.example.com/f"}`,
		"沒有主機":       `{"message":"x","link":"https:///path"}`,
		"時間格式":       `{"message":"x","proposedTime":"明天晚上"}`,
		"圖片 id":      `{"message":"x","imageAttachment":"../etc/passwd"}`,
		"圖片不存在":      `{"message":"x","imageAttachment":"` + strings.Repeat("a", 32) + `.png"}`,
		"太長":         `{"message":"` + strings.Repeat("x", 63207) + `"}`,
		"來源太長":       `{"message":"x","source":"` + strings.Repeat("s", 201) + `"}`,
	} {
		code, out = e.as(alice, "POST", o1+"drafts", body)
		if code != 400 {
			t.Fatalf("%s:要 400,實際 %d %s", name, code, out)
		}
	}
	code, out = e.as(alice, "POST", o1+"drafts", `{"message":"x","pageId":"999"}`)
	e.want(404, code, out, "不認得的專頁")
	code, out = e.as(alice, "POST", o1+"drafts", `{"id":"00000000-0000-4000-8000-000000000000","message":"x"}`)
	e.want(404, code, out, "不存在的草稿")
	code, out = e.as(alice, "GET", o1+"drafts/not-a-uuid", "")
	e.want(404, code, out, "id 格式不對")

	// 清單與篩選
	e.advance(2 * time.Second) // 時間只到秒:隔開才有確定的新舊順序
	e.saveDraft(alice, `{"message":"second","pageId":"`+pageB+`"}`)
	r := getOK(t, e, bob, "drafts")
	if r["total"] != 2.0 || len(list(t, r["drafts"])) != 2 || list(t, r["drafts"])[0].(map[string]any)["message"] != "second" {
		t.Fatalf("新的在前:%v", r)
	}
	if r = getOK(t, e, bob, "drafts?page="+pageB); r["total"] != 1.0 {
		t.Fatalf("%v", r)
	}
	if r = getOK(t, e, bob, "drafts?state=published"); r["total"] != 0.0 || len(list(t, r["drafts"])) != 0 {
		t.Fatalf("%v", r)
	}
	if r = getOK(t, e, bob, "drafts?limit=1"); r["total"] != 2.0 || len(list(t, r["drafts"])) != 1 {
		t.Fatalf("%v", r)
	}
	code, out = e.as(bob, "GET", o1+"drafts?state=nope", "")
	e.want(400, code, out, "state 白名單")
	if g := getOK(t, e, bob, "drafts/"+id); g["id"] != id {
		t.Fatalf("%v", g)
	}

	// 刪除:非作者的成員 403;作者可以;管理員可以
	code, out = e.as(bob, "POST", o1+"drafts/"+id+"/delete", "")
	e.want(403, code, out, "非作者的成員刪")
	code, out = e.as(alice, "POST", o1+"drafts/"+id+"/delete", "")
	e.want(200, code, out, "作者刪")
	code, out = e.as(alice, "GET", o1+"drafts/"+id, "")
	e.want(404, code, out, "刪掉了")
	d2 := e.saveDraft(alice, `{"message":"for admin"}`)
	code, out = e.as(boss, "POST", o1+"drafts/"+d2["id"].(string)+"/delete", "")
	e.want(200, code, out, "管理員刪別人的")
}

func TestDraftImageAttachment(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	img := e.attach(alice, pngBytes)
	d := e.saveDraft(alice, `{"imageAttachment":"`+img+`"}`) // 只有圖片也算有內容
	if d["imageAttachment"] != img || d["imageUrl"] != "/api/attachments/"+img {
		t.Fatalf("%v", d)
	}
	// 接受畫面上傳回來的 /api/attachments/<id> 網址;空字串清掉(清掉後沒內容 → 400)
	id := d["id"].(string)
	if d = e.saveDraft(alice, `{"id":"`+id+`","imageAttachment":"/api/attachments/`+img+`","message":"m"}`); d["imageAttachment"] != img {
		t.Fatalf("%v", d)
	}
	if d = e.saveDraft(alice, `{"id":"`+id+`","imageAttachment":""}`); d["imageAttachment"] != "" || d["imageUrl"] != "" {
		t.Fatalf("%v", d)
	}
	// 別的組織的附件看不到:o2 的圖不能掛在 o1 的草稿
	if _, err := e.svc.SaveAttachment(e.principal(boss), "o2", append(pngBytes, 'x')); err != nil {
		t.Fatal(err)
	}
	other, _ := e.svc.SaveAttachment(e.principal(boss), "o2", append(pngBytes, 'x'))
	code, out := e.as(alice, "POST", o1+"drafts", `{"message":"x","imageAttachment":"`+other+`"}`)
	e.want(400, code, out, "別的組織的附件")
}

func TestDraftsDoNotAcceptAgentCredential(t *testing.T) {
	e, boss, _ := newEnv(t)
	e.setup(boss)
	cred := e.agentCredential(boss)
	for _, c := range []struct{ m, p string }{{"GET", "drafts"}, {"POST", "drafts"}, {"GET", "pages"}, {"POST", "drafts/00000000-0000-4000-8000-000000000000/publish"}, {"POST", "scheduled/1_2/cancel"}} {
		code, out := e.call(cred, c.m, o1+c.p, `{"confirm":true,"message":"x"}`)
		if code != 401 && code != 403 {
			t.Fatalf("角色憑證 %s %s:%d %s", c.m, c.p, code, out)
		}
	}
}

func jsonMap(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

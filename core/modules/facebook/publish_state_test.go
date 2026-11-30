package facebook_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func resolvePath(id string) string { return o1 + "drafts/" + id + "/resolve" }

func saveBody(id, message string) string { return `{"id":"` + id + `","message":"` + message + `"}` }

// Facebook 收下請求後連線中斷:不知道發了沒有,草稿要等人確認,不能直接再發
func TestPublishUnknownOutcomeNeedsPerson(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	img := e.attach(alice, pngBytes)
	id := e.saveDraft(alice, `{"message":"maybe sent","imageAttachment":"`+img+`"}`)["id"].(string)
	e.fg.onFeed = func() { panic(http.ErrAbortHandler) }

	code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.want(502, code, out, "連線中斷")
	g := getOK(t, e, alice, "drafts/"+id)
	if g["state"] != "unconfirmed" || g["error"] == "" {
		t.Fatalf("要停在 unconfirmed 並記錄原因:%v", g)
	}
	if len(e.fg.find("DELETE", "")) != 0 {
		t.Fatal("可能已經發出去了,不能刪照片")
	}
	e.fg.onFeed = nil
	for what, req := range map[string][2]string{
		"再發": {pubPath(id), `{"confirm":true}`},
		"修改": {o1 + "drafts", saveBody(id, "changed")},
		"刪除": {o1 + "drafts/" + id + "/delete", `{}`},
	} {
		code, out = e.browser(boss, "POST", req[0], req[1])
		e.want(409, code, out, "unconfirmed 時"+what)
	}
	if n := len(e.feedPosts()); n != 1 {
		t.Fatalf("不能再送出:%d", n)
	}

	// 處理:要網頁登入的組織管理員、confirm、認得的 outcome
	code, out = e.as(boss, "POST", resolvePath(id), `{"confirm":true,"outcome":"retry"}`)
	e.want(403, code, out, "omx_ token 處理")
	code, out = e.browser(alice, "POST", resolvePath(id), `{"confirm":true,"outcome":"retry"}`)
	e.want(403, code, out, "成員處理")
	code, out = e.browser(boss, "POST", resolvePath(id), `{"outcome":"retry"}`)
	e.want(400, code, out, "沒有 confirm")
	code, out = e.browser(boss, "POST", resolvePath(id), `{"confirm":true,"outcome":"maybe"}`)
	e.want(400, code, out, "不認得的 outcome")

	code, out = e.browser(boss, "POST", resolvePath(id), `{"confirm":true,"outcome":"retry"}`)
	e.want(200, code, out, "確認沒有,可重發")
	if g = getOK(t, e, alice, "drafts/"+id); g["state"] != "draft" || g["error"] != "" {
		t.Fatalf("%v", g)
	}
	code, out = e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.want(200, code, out, "重發")
	code, out = e.browser(boss, "POST", resolvePath(id), `{"confirm":true,"outcome":"retry"}`)
	e.want(409, code, out, "已發佈的沒有東西要處理")
}

func TestResolveAsPublished(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"it is there"}`)["id"].(string)
	e.fg.onFeed = func() { panic(http.ErrAbortHandler) }
	code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
	e.want(502, code, out, "發佈時連線中斷")
	code, out = e.browser(boss, "POST", resolvePath(id), `{"confirm":true,"outcome":"published"}`)
	e.want(200, code, out, "確認已經有")
	if g := getOK(t, e, alice, "drafts/"+id); g["state"] != "published" || g["publishedBy"] == "" || g["publishedAt"] == nil {
		t.Fatalf("%v", g)
	}
}

// 排程的結果不明,人確認「已經在 Facebook 上」:只是排程中,不是已發佈;沒有貼文 id,要能用 Resolve 收掉
func TestResolveScheduledStaysScheduled(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	e.fg.onFeed = func() { panic(http.ErrAbortHandler) }
	unconfirmed := func(msg, when string) string {
		id := e.saveDraft(alice, `{"message":"`+msg+`"}`)["id"].(string)
		code, out := e.browser(boss, "POST", pubPath(id), `{"confirm":true,"when":`+mustJSON(when)+`}`)
		e.want(502, code, out, "排程時連線中斷")
		g := getOK(t, e, alice, "drafts/"+id)
		if !strings.Contains(g["error"].(string), "scheduling for ") || g["publishAt"] != when {
			t.Fatalf("要記下原本排的時間:%v", g)
		}
		code, out = e.browser(boss, "POST", resolvePath(id), `{"confirm":true,"outcome":"published"}`)
		e.want(200, code, out, "確認已經有")
		g = getOK(t, e, alice, "drafts/"+id)
		if g["state"] != "scheduled" || g["scheduledAt"] != when || g["publishedAt"] != nil || g["publishedBy"] == "" || g["graphPostId"] != "" {
			t.Fatalf("要記成排程中:%v", g)
		}
		return id
	}

	// 在「排程」分頁取消了:收回草稿
	id := unconfirmed("cancelled later", e.inHours(2))
	code, out := e.as(boss, "POST", o1+"drafts/"+id+"/delete", `{}`)
	e.want(409, code, out, "排程中不能刪")
	code, out = e.browser(boss, "POST", resolvePath(id), `{"confirm":true,"outcome":"published"}`)
	e.want(409, code, out, "時間還沒到")
	code, out = e.browser(alice, "POST", resolvePath(id), `{"confirm":true,"outcome":"retry"}`)
	e.want(403, code, out, "成員不能收回")
	code, out = e.browser(boss, "POST", resolvePath(id), `{"confirm":true,"outcome":"retry"}`)
	e.want(200, code, out, "收回草稿")
	if g := getOK(t, e, alice, "drafts/"+id); g["state"] != "draft" || g["scheduledAt"] != nil || g["publishedBy"] != "" {
		t.Fatalf("%v", g)
	}

	// 時間到了、發出去了
	when := e.inHours(2)
	id = unconfirmed("goes out", when)
	e.advance(3 * time.Hour)
	code, out = e.browser(boss, "POST", resolvePath(id), `{"confirm":true,"outcome":"published"}`)
	e.want(200, code, out, "到時間後")
	if g := getOK(t, e, alice, "drafts/"+id); g["state"] != "published" || g["publishedAt"] != when {
		t.Fatalf("%v", g)
	}
}

// 發佈進行中:不能改、不能刪、不能處理;超過時限還沒結果(行程中斷)就視為不明
func TestDraftLockedWhilePublishing(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	id := e.saveDraft(alice, `{"message":"in flight"}`)["id"].(string)
	entered, release := e.holdFeed()
	done := make(chan int, 1)
	go func() {
		code, _ := e.browser(boss, "POST", pubPath(id), `{"confirm":true}`)
		done <- code
	}()
	<-entered
	code, out := e.as(alice, "POST", o1+"drafts", saveBody(id, "too late"))
	e.want(409, code, out, "發佈中修改")
	code, out = e.as(alice, "POST", o1+"drafts/"+id+"/delete", `{}`)
	e.want(409, code, out, "發佈中刪除")
	code, out = e.browser(boss, "POST", resolvePath(id), `{"confirm":true,"outcome":"retry"}`)
	e.want(409, code, out, "發佈中處理")
	if g := getOK(t, e, alice, "drafts/"+id); g["state"] != "publishing" {
		t.Fatalf("%v", g)
	}
	e.advance(6 * time.Minute)
	if g := getOK(t, e, alice, "drafts/"+id); g["state"] != "unconfirmed" {
		t.Fatalf("太久沒結果要變成要人確認:%v", g)
	}
	release()
	if code := <-done; code != 200 {
		t.Fatalf("發佈:%d", code)
	}
}

func TestDraftVersionConflict(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	d := e.saveDraft(alice, `{"message":"v1"}`)
	id, v1 := d["id"].(string), mustJSON(d["version"])
	d2 := e.saveDraft(boss, saveBody(id, "someone else"))
	if mustJSON(d2["version"]) == v1 {
		t.Fatalf("寫入要換版本:%v", d2)
	}
	code, out := e.as(alice, "POST", o1+"drafts", `{"id":"`+id+`","message":"mine","version":`+v1+`}`)
	e.want(409, code, out, "用舊版本存")
	if g := getOK(t, e, alice, "drafts/"+id); g["message"] != "someone else" {
		t.Fatalf("不能蓋掉:%v", g)
	}
	code, out = e.browser(boss, "POST", pubPath(id), `{"confirm":true,"version":`+v1+`}`)
	e.want(409, code, out, "用舊版本發佈")
	if len(e.feedPosts()) != 0 {
		t.Fatal("不該送出")
	}
	code, out = e.as(alice, "POST", o1+"drafts", `{"id":"`+id+`","message":"mine","version":`+mustJSON(d2["version"])+`}`)
	e.want(200, code, out, "用現在的版本存")
}

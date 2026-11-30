package facebook_test

import (
	"strings"
	"testing"

	"omixor-core/service"
)

// 功能關掉時 REST 和 MCP 一致:讀取、存草稿、發佈、處理結果不明都 403;設定、刪草稿、取消排程與管理員看排程清單照常
func TestRESTFeatureGate(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	draft := e.saveDraft(alice, `{"message":"pending"}`)["id"].(string)
	sched := e.saveDraft(alice, `{"message":"later"}`)["id"].(string)
	code, out := e.browser(boss, "POST", pubPath(sched), `{"confirm":true,"when":`+mustJSON(e.inHours(5))+`}`)
	e.want(200, code, out, "排程")
	post := result(t, out)["graphPostId"].(string)
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"automation.facebook": false}}); err != nil {
		t.Fatal(err)
	}
	off := func(code int, out, what string) {
		t.Helper()
		e.want(403, code, out, what)
		if !strings.Contains(out, "automation.facebook") {
			t.Fatalf("%s:要說明是功能關閉:%s", what, out)
		}
	}
	hits := e.fg.hits()
	for _, path := range []string{"pages", "posts", "insights", "drafts", "drafts/" + draft, "scheduled"} {
		code, out = e.as(alice, "GET", o1+path, "")
		off(code, out, "成員讀 "+path)
	}
	code, out = e.as(alice, "POST", o1+"drafts", `{"message":"x"}`)
	off(code, out, "存草稿")
	code, out = e.browser(boss, "POST", pubPath(draft), `{"confirm":true}`)
	off(code, out, "發佈")
	code, out = e.browser(boss, "POST", pubPath(draft), `{"confirm":true,"when":`+mustJSON(e.inHours(5))+`}`)
	off(code, out, "排程發佈")
	code, out = e.browser(boss, "POST", o1+"drafts/"+draft+"/resolve", `{"confirm":true,"outcome":"retry"}`)
	off(code, out, "處理結果不明")
	if e.fg.hits() != hits {
		t.Fatal("功能關掉不該連 Graph")
	}

	code, out = e.as(boss, "GET", o1+"settings", "")
	e.want(200, code, out, "設定照常")
	code, out = e.as(boss, "GET", o1+"scheduled", "")
	e.want(200, code, out, "管理員看排程清單")
	code, out = e.browser(boss, "POST", o1+"scheduled/"+post+"/cancel", `{"confirm":true,"page":"`+pageA+`"}`)
	e.want(200, code, out, "取消排程")
	if len(e.fg.find("DELETE", "/"+post)) != 1 {
		t.Fatal("要向 Graph 刪掉排程貼文")
	}
	code, out = e.as(alice, "POST", o1+"drafts/"+draft+"/delete", "")
	e.want(200, code, out, "刪草稿")
}

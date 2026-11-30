package server

import "testing"

// 網頁層發佈類路由(WebPublish)的共用斷言:稽核 web.publish 與限頻,各外掛的 server 測試共用。

// webPublishLogs 目前有幾筆稽核 web.publish
func webPublishLogs(t *testing.T, o *oaHTTP) int {
	t.Helper()
	list, err := o.svc.Store.ListAudit(500)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, a := range list {
		if a.Action == "web.publish" {
			n++
		}
	}
	return n
}

// wantPublishThrottled 帶 confirm 一直發到 429:同一個限頻群組每人每分鐘 throttlePerUser 次(used = 呼叫前已用掉的次數),
// 放行的請求回 passed(模組的結果)而且各記一筆 web.publish,被限頻的不記
func wantPublishThrottled(t *testing.T, o *oaHTTP, tok, path string, passed, used int) {
	t.Helper()
	before := webPublishLogs(t, o)
	allowed := 0
	for i := 0; i < throttlePerUser+2; i++ {
		c := browser(o, tok, "POST", path, `{"confirm":true}`).Code
		if c == 429 {
			break
		}
		if c != passed {
			t.Fatalf("限頻前 %s:%d,要 %d", path, c, passed)
		}
		allowed++
	}
	if allowed != throttlePerUser-used {
		t.Fatalf("限頻上限:又放行了 %d 次,要 %d", allowed, throttlePerUser-used)
	}
	if got := webPublishLogs(t, o); got != before+allowed {
		t.Fatalf("稽核筆數 %d,要 %d(被限頻的不記)", got, before+allowed)
	}
}

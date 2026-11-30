package jira_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"omixor-core/modules/jira"
)

// 每個組織一次一個、兩次之間至少隔 10 秒:否則 429(沒打 Jira、沒寫資料);時間過了就可以
func TestImportGate(t *testing.T) {
	e, cloud, _ := cloudEnv(t)
	e.advance(time.Minute)
	if code, out := e.do(e.boss, "POST", importPath, `{"projects":["EDU"]}`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	searches := cloud.hit("/rest/api/2/search/jql")
	e.advance(5 * time.Second)
	code, out := e.do(e.boss, "POST", importPath, `{"projects":["EDU"]}`)
	if code != 429 || !strings.Contains(out, "every 10 seconds") || cloud.hit("/rest/api/2/search/jql") != searches {
		t.Fatalf("間隔不足要 429 且不打 Jira:%d %s", code, out)
	}
	e.advance(6 * time.Second)
	if code, out = e.do(e.boss, "POST", importPath, `{"projects":["EDU"]}`); code != 200 {
		t.Fatalf("過了間隔要可以:%d %s", code, out)
	}
	// 沒權限的人不會佔到閘門
	if code, _ = e.do(e.alice, "POST", importPath, `{"projects":["EDU"]}`); code != 403 {
		t.Fatalf("成員:%d", code)
	}
	// 參數錯誤不佔閘門(在進場之前檢查)
	e.advance(time.Minute)
	if code, _ = e.do(e.boss, "POST", importPath, `{"projects":[]}`); code != 400 {
		t.Fatal("要 400")
	}
	if code, out = e.do(e.boss, "POST", importPath, `{"projects":["EDU"]}`); code != 200 {
		t.Fatalf("400 之後不該被閘門擋:%d %s", code, out)
	}
}

// 憑證被 Jira 拒絕(換掉或撤銷):502,說明要管理員重設,不含機密;不寫任何 Issue
func TestImportUpstreamRejectsCredential(t *testing.T) {
	e, cloud, _ := cloudEnv(t)
	cloud.auth = "Basic other"
	code, out := e.imp(`{"projects":["EDU"]}`)
	if code != 502 || !strings.Contains(out, "rejected the stored credential") {
		t.Fatalf("%d %s", code, out)
	}
	noSecrets(t, "上游拒絕", out)
	if len(e.issuesByLink()) != 0 {
		t.Fatal("失敗不該寫入")
	}
	// JQL 被 Jira 拒絕:400 帶 Jira 的說明
	cloud.auth = cloudBasic
	if code, out = e.imp(`{"projects":["EDU"],"jql":"((("}`); code != 400 || !strings.Contains(out, "Jira rejected the query: Error in the JQL Query") {
		t.Fatalf("JQL 錯誤要帶 Jira 的說明:%d %s", code, out)
	}
}

// 一筆 Issue 的留言超過 200 則:只取前 200 則並警告
func TestImportCommentCap(t *testing.T) {
	e, cloud, _ := cloudEnv(t)
	var many []any
	for i := 0; i < 250; i++ {
		many = append(many, comment(fmt.Sprintf("%d", 1000+i), fmt.Sprintf("c%d", i)))
	}
	cloud.mu.Lock()
	cloud.comments["EDU-1"] = many
	cloud.issues[0]["fields"].(map[string]any)["comment"] = map[string]any{"comments": many[:1], "total": 250}
	cloud.mu.Unlock()
	code, out := e.imp(`{"projects":["EDU"]}`)
	r := result(t, out)
	if code != 200 || num(r, "comments") != 200 || !strings.Contains(out, "only the first 200 comments") {
		t.Fatalf("%d %s", code, out)
	}
	if got := e.issuesByLink()["https://"+cloudHost+"/browse/EDU-1"]; len(got.Comments) != 200 {
		t.Fatalf("留言數:%d", len(got.Comments))
	}
}

// 時間到:已讀完的先寫進去,回 timedOut 與 more;重呼叫同一個請求(已匯入的 skipped)
func TestImportTimeout(t *testing.T) {
	e, cloud, _ := cloudEnv(t)
	jira.SetImportTimeout(t, 400*time.Millisecond)
	cloud.slowKey = "EDU-1" // EDU-1 的留言要另外讀,卡住直到時限
	cloud.mu.Lock()
	cloud.issues = []map[string]any{cloud.issues[2], cloud.issues[0]} // EDU-3 先處理完,EDU-1 卡住
	cloud.mu.Unlock()
	code, out := e.imp(`{"projects":["EDU"]}`)
	r := result(t, out)
	if code != 200 || r["timedOut"] != true || r["more"] != true || num(r, "created") != 1 || len(e.issuesByLink()) != 1 {
		t.Fatalf("%d %s", code, out)
	}
	cloud.slowKey = ""
	code, out = e.imp(`{"projects":["EDU"]}`)
	r = result(t, out)
	if code != 200 || r["timedOut"] != nil || num(r, "created") != 1 || num(r, "skipped") != 1 {
		t.Fatalf("重呼叫:%d %s", code, out)
	}
}

// 某一筆的留言讀不到(上游 500):那一筆記在 fetchErrors(不含上游內容),其他筆照常
func TestImportFetchErrorPerIssue(t *testing.T) {
	e, cloud, _ := cloudEnv(t)
	cloud.failKey = "EDU-1"
	code, out := e.imp(`{"projects":["EDU"]}`)
	r := result(t, out)
	if code != 200 || num(r, "created") != 1 || num(r, "fetched") != 2 || !strings.Contains(out, `"key":"EDU-1"`) {
		t.Fatalf("%d %s", code, out)
	}
	noSecrets(t, "fetchErrors", out)
	if strings.Contains(out, "boom") {
		t.Fatalf("不帶上游的內容:%s", out)
	}
}

// 留言與標題超長:先截好,不拖垮整批
func TestImportOversizedFieldsAreClipped(t *testing.T) {
	e, cloud, _ := cloudEnv(t)
	huge := strings.Repeat("字", 100_000) // 300 KB
	cloud.mu.Lock()
	f := cloud.issues[2]["fields"].(map[string]any)
	f["summary"] = strings.Repeat("題", 2000)
	f["description"] = huge
	f["comment"] = map[string]any{"comments": []any{comment("11", strings.Repeat("留", 40_000))}, "total": 1}
	cloud.mu.Unlock()
	code, out := e.imp(`{"projects":["EDU"]}`)
	r := result(t, out)
	if code != 200 || num(r, "created") != 2 || r["errors"] != nil {
		t.Fatalf("%d %.300s", code, out)
	}
	got := e.issuesByLink()["https://"+cloudHost+"/browse/EDU-3"]
	if len(got.Title) > 1000 || len(got.Body) > 256<<10 || !strings.HasSuffix(got.Body, "(truncated)") {
		t.Fatalf("要截斷:title %d body %d", len(got.Title), len(got.Body))
	}
}

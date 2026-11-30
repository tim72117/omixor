package jira_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/modules/jira"
	"omixor-core/service"
)

const importPath = o1 + "/import"

func cloudEnv(t *testing.T) (*env, *fakeJira, *net) {
	t.Helper()
	cloud := newFake(cloudHost, true, cloudBasic)
	n := newNet(cloud)
	e := newEnv(t, n)
	e.setup("https://"+cloudHost, "basic", cloudEmail+":"+cloudToken)
	return e, cloud, n
}

// imp 管理員匯入(兩次之間自動讓閘門的時鐘走過間隔)
func (e *env) imp(body string) (int, string) {
	e.t.Helper()
	e.advance(jira.GapBetweenImports + time.Second)
	return e.do(e.boss, "POST", importPath, body)
}

func TestProjects(t *testing.T) {
	e, _, _ := cloudEnv(t)
	code, out := e.do(e.boss, "GET", o1+"/projects", "")
	if code != 200 || !strings.Contains(out, `"key":"ABC"`) || strings.Index(out, "ABC") > strings.Index(out, "EDU") {
		t.Fatalf("專案要依代碼排序:%d %s", code, out)
	}
	noSecrets(t, "專案", out)
	if code, _ = e.do(e.alice, "GET", o1+"/projects", ""); code != 403 {
		t.Fatalf("成員不能讀專案清單:%d", code)
	}
	if code, _ = e.do(e.carol, "GET", o1+"/projects", ""); code != 403 {
		t.Fatalf("非成員:%d", code)
	}
}

func TestProjectsNeedCredential(t *testing.T) {
	e := newEnv(t, newNet())
	if code, out := e.do(e.boss, "GET", o1+"/projects", ""); code != 400 { // 還沒設網址
		t.Fatalf("%d %s", code, out)
	}
	e.do(e.boss, "POST", o1+"/settings", `{"baseUrl":"https://`+cloudHost+`"}`)
	if code, out := e.do(e.boss, "GET", o1+"/projects", ""); code != 404 || !strings.Contains(out, "no Jira credential") {
		t.Fatalf("沒憑證:%d %s", code, out)
	}
}

// 第一次匯入新增、第二次冪等(skipped);連結、狀態、優先度、標籤、作者、留言、附件
func TestImportCreatesThenIdempotent(t *testing.T) {
	e, cloud, n := cloudEnv(t)
	code, out := e.imp(`{"projects":["EDU"]}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	noSecrets(t, "匯入", out)
	r := result(t, out)
	// 預設不含已完成的:EDU-1、EDU-3
	if num(r, "created") != 2 || num(r, "fetched") != 2 || num(r, "comments") != 3 || num(r, "images") != 2 || r["more"] != false || r["nextCursor"] != nil {
		t.Fatalf("第一次:%s", out)
	}
	if !strings.Contains(cloud.lastJQL(), `project in ("EDU")`) || !strings.Contains(cloud.lastJQL(), "statusCategory != Done") || !strings.HasSuffix(cloud.lastJQL(), "ORDER BY created ASC") {
		t.Fatalf("JQL:%s", cloud.lastJQL())
	}
	by := e.issuesByLink()
	i1, ok := by["https://"+cloudHost+"/browse/EDU-1"]
	if !ok || i1.Source != "Jira EDU-1" || i1.Title != "登入頁跑版" || i1.Status != "open" || i1.Priority != "high" {
		t.Fatalf("EDU-1:%+v", i1)
	}
	for _, l := range []string{"jira", "EDU", "Bug", "ui"} {
		if !hasLabel(i1.Labels, l) {
			t.Fatalf("標籤少了 %s:%v", l, i1.Labels)
		}
	}
	if len(i1.Comments) != 3 || i1.Comments[0].ID != "jira-11" || i1.Comments[2].ID != "jira-13" {
		t.Fatalf("留言:%+v", i1.Comments)
	}
	// 圖片:同主機(含 Cloud 的 media 轉址)存成附件,內文換成 /api/attachments/<id>;別的主機的附件整個忽略
	if strings.Count(i1.Body, "![shot.png](/api/attachments/") != 1 || strings.Count(i1.Body, "![media.png](/api/attachments/") != 1 {
		t.Fatalf("內文圖片:%q", i1.Body)
	}
	if !strings.Contains(i1.Body, "#### Jira 附件") || !strings.Contains(i1.Body, "- [spec.pdf](https://"+cloudHost+"/rest/api/2/attachment/content/901)") {
		t.Fatalf("附件清單:%q", i1.Body)
	}
	if strings.Contains(i1.Body, "evil") || n.contacted(evilHost) {
		t.Fatalf("別的主機的附件要忽略:%q", i1.Body)
	}
	id := attachmentIDIn(t, i1.Body, "shot.png")
	data, mime, err := e.svc.GetAttachment(e.principal(), "o1", id)
	if err != nil || mime != "image/png" || string(data) != string(fakePNG) {
		t.Fatalf("附件沒存好:%v %s", err, mime)
	}
	// 憑證只送到 Jira,轉址到 media 主機時拿掉了
	if n.sawAuth(mediaHost, "Basic") || n.sawAuth(evilHost, "Basic") || !n.sawAuth(cloudHost, "Basic") {
		t.Fatal("憑證外流")
	}
	if cloud.hit("/rest/api/2/attachment/content/900") != 1 || cloud.hit("/rest/api/2/attachment/content/902") != 1 {
		t.Fatalf("圖片各下載一次:%v", cloud.hits)
	}
	if by["https://"+cloudHost+"/browse/EDU-3"].Status != "open" {
		t.Fatal("EDU-3")
	}
	// 第二次:全部 skipped、圖片不重下載
	code, out = e.imp(`{"projects":["EDU"]}`)
	r = result(t, out)
	if code != 200 || num(r, "created") != 0 || num(r, "updated") != 0 || num(r, "skipped") != 2 {
		t.Fatalf("第二次要冪等:%d %s", code, out)
	}
	if cloud.hit("/rest/api/2/attachment/content/900") != 1 {
		t.Fatal("再匯入不該重下載圖片")
	}
	// 含已完成的:EDU-2 新增、已關閉、closedAt = resolutiondate
	code, out = e.imp(`{"projects":["EDU"],"includeClosed":true}`)
	r = result(t, out)
	if code != 200 || num(r, "created") != 1 || num(r, "skipped") != 2 {
		t.Fatalf("含已完成:%d %s", code, out)
	}
	i2 := e.issuesByLink()["https://"+cloudHost+"/browse/EDU-2"]
	if i2.Status != "closed" || i2.Priority != "low" || i2.ClosedAt == nil || i2.ClosedAt.UTC().Format("2006-01-02") != "2024-02-02" {
		t.Fatalf("EDU-2:%+v", i2)
	}
}

func hasLabel(ls []string, l string) bool {
	for _, x := range ls {
		if x == l {
			return true
		}
	}
	return false
}

func (e *env) principal() *model.Principal {
	e.t.Helper()
	p, err := e.svc.Authenticate(e.boss.Token())
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func attachmentIDIn(t *testing.T, body, name string) string {
	t.Helper()
	pre := "![" + name + "](/api/attachments/"
	i := strings.Index(body, pre)
	if i < 0 {
		t.Fatalf("內文沒有 %s 的圖片:%q", name, body)
	}
	rest := body[i+len(pre):]
	return rest[:strings.Index(rest, ")")]
}

// Jira 改了內容與留言:更新;人在 omixor 留的留言保留,Jira 刪掉的留言跟著刪
func TestImportUpdateKeepsManualComments(t *testing.T) {
	e, cloud, _ := cloudEnv(t)
	if code, out := e.imp(`{"projects":["EDU"]}`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	link := "https://" + cloudHost + "/browse/EDU-1"
	i1 := e.issuesByLink()[link]
	if _, err := e.boss.AddIssueComment("o1", i1.ID, service.CommentInput{Text: "我在 omixor 留的"}); err != nil {
		t.Fatal(err)
	}
	// Jira 那邊:標題改了、第二則留言刪了、第三則改了字
	cloud.mu.Lock()
	cloud.issues[0]["fields"].(map[string]any)["summary"] = "登入頁跑版(已確認)"
	cloud.comments["EDU-1"] = []any{comment("11", "第一則"), comment("13", "第三則改過")}
	cloud.mu.Unlock()
	code, out := e.imp(`{"projects":["EDU"]}`)
	r := result(t, out)
	if code != 200 || num(r, "updated") != 1 || num(r, "skipped") != 1 {
		t.Fatalf("%d %s", code, out)
	}
	got := e.issuesByLink()[link]
	if got.ID != i1.ID || got.Title != "登入頁跑版(已確認)" {
		t.Fatalf("要更新同一筆:%+v", got)
	}
	var ids, texts []string
	for _, c := range got.Comments {
		ids = append(ids, c.ID)
		texts = append(texts, c.Text)
	}
	joined := strings.Join(texts, "|")
	if len(got.Comments) != 3 || !strings.Contains(joined, "我在 omixor 留的") || !strings.Contains(joined, "第三則改過") || strings.Contains(joined, "第二則") {
		t.Fatalf("留言:%v %v", ids, texts)
	}
}

// Server / Data Center:沒有 search/jql(404)改用 startAt 分頁;max 與 nextCursor;游標綁查詢
func TestImportPagingDC(t *testing.T) {
	dc := newFake(dcHost, false, "Bearer "+dcToken)
	n := newNet(dc)
	e := newEnv(t, n)
	e.setup("https://"+dcHost, "pat", dcToken)
	if !n.sawAuth(dcHost, "Bearer") {
		t.Fatal("pat 要帶 Bearer")
	}
	code, out := e.imp(`{"projects":["EDU"],"includeClosed":true,"max":2}`)
	r := result(t, out)
	if code != 200 || num(r, "fetched") != 2 || num(r, "total") != 3 || r["more"] != true || r["nextCursor"] == nil {
		t.Fatalf("第一頁:%d %s", code, out)
	}
	if dc.hit("/rest/api/2/search/jql") != 1 || dc.hit("/rest/api/2/search") != 1 {
		t.Fatalf("要先試新端點再退到舊的:%v", dc.hits)
	}
	cursor := r["nextCursor"].(string)
	// 游標綁查詢:換專案或條件的舊游標被拒
	if code, out = e.imp(`{"projects":["ABC"],"includeClosed":true,"max":2,"cursor":"` + cursor + `"}`); code != 400 {
		t.Fatalf("別的查詢的游標要 400:%d %s", code, out)
	}
	for _, bad := range []string{"not-a-cursor", strings.Repeat("A", 3000)} {
		if code, _ = e.imp(`{"projects":["EDU"],"includeClosed":true,"cursor":"` + bad + `"}`); code != 400 {
			t.Fatalf("壞游標要 400:%d", code)
		}
	}
	code, out = e.imp(`{"projects":["EDU"],"includeClosed":true,"max":2,"cursor":"` + cursor + `"}`)
	r = result(t, out)
	if code != 200 || num(r, "fetched") != 1 || num(r, "created") != 1 || r["more"] != false || r["nextCursor"] != nil {
		t.Fatalf("第二頁:%d %s", code, out)
	}
	if len(e.issuesByLink()) != 3 {
		t.Fatalf("三筆都要進來:%d", len(e.issuesByLink()))
	}
}

func TestImportPagingCloud(t *testing.T) {
	e, _, _ := cloudEnv(t)
	code, out := e.imp(`{"projects":["EDU"],"includeClosed":true,"max":1}`)
	r := result(t, out)
	if code != 200 || num(r, "fetched") != 1 || r["total"] != nil || r["more"] != true {
		t.Fatalf("%d %s", code, out)
	}
	cur := r["nextCursor"].(string)
	for i := 0; i < 2; i++ {
		code, out = e.imp(`{"projects":["EDU"],"includeClosed":true,"max":1,"cursor":"` + cur + `"}`)
		r = result(t, out)
		if code != 200 || num(r, "created") != 1 {
			t.Fatalf("第 %d 頁:%d %s", i+2, code, out)
		}
		cur, _ = r["nextCursor"].(string)
	}
	if cur != "" || r["more"] != false {
		t.Fatalf("最後一頁不該有游標:%s", out)
	}
}

// 功能關掉時 REST 匯入也 403(和 MCP jira_import 一致),不連 Jira
func TestImportFeatureGate(t *testing.T) {
	e, cloud, _ := cloudEnv(t)
	must(t, func() error {
		_, err := e.boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"development.jira": false}})
		return err
	})
	if code, out := e.imp(`{"projects":["EDU"]}`); code != 403 || !strings.Contains(out, "development.jira") {
		t.Fatalf("%d %s", code, out)
	}
	if cloud.lastJQL() != "" {
		t.Fatal("功能關掉不該查 Jira")
	}
}

// 參數與上限
func TestImportLimitsAndValidation(t *testing.T) {
	e, cloud, _ := cloudEnv(t)
	for name, body := range map[string]string{
		"沒有專案":     `{"projects":[]}`,
		"專案代碼不對":   `{"projects":["EDU\" OR 1=1"]}`,
		"超過 100 筆": fmt.Sprintf(`{"projects":["EDU"],"max":%d}`, jira.MaxPerCall+1),
		"max 負數":   `{"projects":["EDU"],"max":-1}`,
		"jql 含排序":  `{"projects":["EDU"],"jql":"labels = a ORDER  BY key"}`,
		"jql 太長":   `{"projects":["EDU"],"jql":"` + strings.Repeat("a", 2001) + `"}`,
		"專案太多":     `{"projects":["A1","A2","A3","A4","A5","A6","A7","A8","A9","B1","B2","B3","B4","B5","B6","B7","B8","B9","C1","C2","C3"]}`,
	} {
		if code, out := e.imp(body); code != 400 {
			t.Errorf("%s 要 400:%d %s", name, code, out)
		}
	}
	// 專案代碼的引號會被跳脫、額外 JQL 用括號包起來
	if code, out := e.imp(`{"projects":["EDU","abc_1"],"jql":"labels = ui OR labels = x"}`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if want := `project in ("EDU","abc_1") AND (labels = ui OR labels = x) AND statusCategory != Done ORDER BY created ASC`; cloud.lastJQL() != want {
		t.Fatalf("JQL:%s", cloud.lastJQL())
	}
}

// 功能關掉時專案清單也 403(會用組織的憑證讀 Jira);設定照常
func TestProjectsFeatureGate(t *testing.T) {
	e, _, _ := cloudEnv(t)
	must(t, func() error {
		_, err := e.boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"development.jira": false}})
		return err
	})
	code, out := e.do(e.boss, "GET", "/api/orgs/o1/integrations/jira/projects", "")
	if code != 403 || !strings.Contains(out, "development.jira") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out = e.do(e.boss, "GET", "/api/orgs/o1/integrations/jira/settings", ""); code != 200 {
		t.Fatalf("設定照常:%d %s", code, out)
	}
}

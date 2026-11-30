package service_test

import (
	"strings"
	"testing"

	"omixor-core/model"
	"omixor-core/service"
)

// 動態牆:由稽核紀錄組出,看得到什麼照呼叫者現在的權限;受限專案的內容(含自由訊息裡提到的)不能從動態牆漏出去。

func feedTexts(t *testing.T, e *rEnv, p *model.Principal) string {
	t.Helper()
	page, err := e.svc.ListActivity(p, "o1", model.ActivityQuery{Limit: model.ActivityMaxLimit})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, i := range page.Items {
		b.WriteString(i.Text + "|" + i.Ref + "\n")
	}
	return b.String()
}

func TestActivityRestrictedNeverLeaks(t *testing.T) {
	e := newREnv(t)
	post := func(p *model.Principal, text, project string) {
		t.Helper()
		if _, err := e.svc.PostActivity(p, "o1", model.ActivityInput{Text: text, Project: project}); err != nil {
			t.Fatal(err)
		}
	}
	post(e.bob, "機密進度更新", e.sec.ID)
	post(e.bob, "順便提一下 SEC-1 快好了", "")
	post(e.bob, "舊編號 APP-2 也是機密的", "")
	post(e.bob, "標題是 機密 Issue 標題", "")
	post(e.bob, "公開消息 APP-1", "")

	outsider := feedTexts(t, e, e.alice)
	for _, leak := range []string{"機密", "SEC-", "APP-2", e.secDoc.ID + "「"} {
		if strings.Contains(outsider, leak) {
			t.Fatalf("非成員的動態不能出現 %q:\n%s", leak, outsider)
		}
	}
	if !strings.Contains(outsider, "公開消息 APP-1") || !strings.Contains(outsider, "|APP-1\n") {
		t.Fatalf("公開的內容要看得到:\n%s", outsider)
	}
	for name, p := range map[string]*model.Principal{"bob": e.bob, "boss": e.boss} {
		seen := feedTexts(t, e, p)
		for _, want := range []string{"機密進度更新", "SEC-1", "舊編號 APP-2"} {
			if !strings.Contains(seen, want) {
				t.Fatalf("%s 要看得到 %q:\n%s", name, want, seen)
			}
		}
	}
}

func TestActivityFollowsCurrentVisibility(t *testing.T) {
	e := newREnv(t)
	if err := e.svc.RemoveProjectMember(e.boss, "o1", e.sec.ID, "bob@x"); err != nil {
		t.Fatal(err)
	}
	if seen := feedTexts(t, e, e.bob); strings.Contains(seen, "SEC-1") {
		t.Fatalf("移出專案後舊的動態也不能看到:\n%s", seen)
	}
}

func TestActivityPostRules(t *testing.T) {
	e := newREnv(t)
	for name, p := range map[string]*model.Principal{"角色憑證": e.cto, "別的組織": e.eve} {
		if _, err := e.svc.PostActivity(p, "o1", model.ActivityInput{Text: "x"}); service.Code(err) != 403 {
			t.Fatalf("%s 不能寫:%v", name, err)
		}
		if _, err := e.svc.ListActivity(p, "o1", model.ActivityQuery{}); service.Code(err) != 403 {
			t.Fatalf("%s 不能讀:%v", name, err)
		}
	}
	if _, err := e.svc.PostActivity(e.alice, "o1", model.ActivityInput{Text: "x", Project: e.sec.ID}); service.Code(err) != 404 {
		t.Fatalf("看不到的專案要 404:%v", err)
	}
	for name, in := range map[string]model.ActivityInput{
		"空白":  {Text: "  "},
		"太長":  {Text: strings.Repeat("字", model.ActivityTextMax+1)},
		"壞圖示": {Text: "x", Icon: "<script>"},
		"壞區段": {Text: "x", Section: "nope"},
	} {
		if _, err := e.svc.PostActivity(e.alice, "o1", in); service.Code(err) != 400 {
			t.Fatalf("%s 要 400:%v", name, err)
		}
	}
	item, err := e.svc.PostActivity(e.alice, "o1", model.ActivityInput{Text: " 部署完成 "})
	if err != nil || item.Text != "部署完成" || item.Icon != model.ActivityDefaultIcon || item.Section != model.ActivityDefaultSection || item.Actor == nil {
		t.Fatalf("%+v %v", item, err)
	}
	// 回傳的 id 就是清單裡那一筆的
	page, err := e.svc.ListActivity(e.alice, "o1", model.ActivityQuery{Limit: 1})
	if err != nil || len(page.Items) != 1 || item.ID == 0 || page.Items[0].ID != item.ID {
		t.Fatalf("id:%d %+v %v", item.ID, page, err)
	}
}

func TestActivityPaging(t *testing.T) {
	e := newREnv(t)
	for _, text := range []string{"一", "二", "三"} {
		if _, err := e.svc.PostActivity(e.alice, "o1", model.ActivityInput{Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := e.svc.ListActivity(e.alice, "o1", model.ActivityQuery{Limit: 2})
	if err != nil || len(first.Items) != 2 || first.Items[0].Text != "三" || first.Next == 0 {
		t.Fatalf("%+v %v", first, err)
	}
	rest, err := e.svc.ListActivity(e.alice, "o1", model.ActivityQuery{Limit: 2, Before: first.Next})
	if err != nil || len(rest.Items) == 0 || rest.Items[0].Text != "一" {
		t.Fatalf("%+v %v", rest, err)
	}
}

func TestOrgChangeStamp(t *testing.T) {
	e := newREnv(t)
	stamp := func() string {
		t.Helper()
		s, err := e.svc.OrgChangeStamp(e.boss, "o1")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := stamp()
	if stamp() != before {
		t.Fatal("沒有變更時戳記不變")
	}
	if _, err := e.svc.PostChannelMessage(e.boss, "o1", e.secChannel, service.PostInput{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	after := stamp()
	if after == before {
		t.Fatal("發頻道訊息(沒有稽核)戳記也要變")
	}
}

// 綁著受限 Issue 的頻道:頻道成員但不是專案成員的人,看得到頻道,但動態牆不能出現它(ListChannels 只是把綁定清空)。
func TestActivityHiddenBoundChannel(t *testing.T) {
	e := newREnv(t)
	if seen := feedTexts(t, e, e.alice); strings.Contains(seen, "機密討論") {
		t.Fatalf("綁受限 Issue 的頻道不能出現:\n%s", seen)
	}
	if seen := feedTexts(t, e, e.boss); !strings.Contains(seen, "為 SEC-1 建立對話頻道「機密討論」") {
		t.Fatalf("看得到 Issue 的人要看得到:\n%s", seen)
	}
}

// 自由訊息沒帶 project 但提到受限內容(專案名稱、短標題、頻道名稱、代號、永久刪除的 key):非成員整筆看不到。
func TestActivityMentionsOfHiddenContent(t *testing.T) {
	e := newREnv(t)
	short, err := e.svc.CreateIssue(e.boss, "o1", service.IssueInput{Title: "當機了", Project: sp(e.sec.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.PurgeIssue(e.boss, "o1", e.movedIssue.ID); err != nil {
		t.Fatal(err)
	}
	secrets := []string{
		"甲:機密 那邊的事",
		"乙:" + short.Title + "要處理",
		"丙:去 機密討論 看",
		"丁:" + strings.ToLower(short.Key) + " 好了",
		"戊:SEC-999 不存在也不顯示",
		"己:APP-2 已經永久刪除",
		"庚:" + e.secDoc.ID + " 更新了",
	}
	for _, text := range append(secrets, "辛:UTF-8 與 INC-3 照常顯示") {
		if _, err := e.svc.PostActivity(e.boss, "o1", model.ActivityInput{Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	seen := feedTexts(t, e, e.alice)
	for _, text := range secrets {
		if head, _, _ := strings.Cut(text, ":"); strings.Contains(seen, head+":") {
			t.Errorf("非成員不能看到:%s", text)
		}
	}
	if !strings.Contains(seen, "辛:") {
		t.Fatalf("不相干的訊息要看得到:\n%s", seen)
	}
}

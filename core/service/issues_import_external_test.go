package service_test

import (
	"strings"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// 外部來源(Jira)匯入:ImportExternalIssues

func extOpt() service.ExternalImportOptions {
	return service.ExternalImportOptions{CommentIDPrefix: "jira-"}
}

func extTime(h int) model.Time {
	return model.Time{Time: time.Date(2024, 1, 2, h, 0, 0, 0, time.UTC)}
}

func extIssue(n string) service.ExternalIssue {
	return service.ExternalIssue{ExternalLink: "https://j.example/browse/" + n, Source: "Jira " + n, Title: "標題 " + n, Body: "內文",
		Author: "alice@x", CreatedAt: extTime(1), UpdatedAt: extTime(2),
		Comments: []service.ExternalComment{{ExternalID: "1", Author: "Bob Outsider", At: extTime(3), Text: "外部留言"}}}
}

func extByLink(t *testing.T, svc *service.Service, p *model.Principal, link string) model.Issue {
	t.Helper()
	for _, i := range allIssues(t, svc, p, "o1") {
		if i.Link == link {
			return i
		}
	}
	t.Fatalf("找不到 %s", link)
	return model.Issue{}
}

func TestImportExternalAuthz(t *testing.T) {
	svc, st, root, boss := impEnv(t)
	alice := alice0(t, svc)
	it := []service.ExternalIssue{extIssue("A-1")}
	if _, err := svc.ImportExternalIssues(alice, "o1", it, extOpt()); !isCode(err, 403) {
		t.Fatal("成員要 403", err)
	}
	_ = st.CreateOrg(model.Org{ID: "o2", Name: "二", CreatedAt: model.Now()})
	if _, err := svc.ImportExternalIssues(boss, "o2", it, extOpt()); !isCode(err, 403) {
		t.Fatal("別的組織要 403", err)
	}
	if _, err := svc.ImportExternalIssues(boss, "o1", it, extOpt()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ImportExternalIssues(root, "o1", []service.ExternalIssue{extIssue("A-2")}, extOpt()); err != nil {
		t.Fatal(err)
	}
}

func isCode(err error, code int) bool {
	e, ok := err.(*service.Error)
	return ok && e.Code == code
}

// 新增保留時間與建立者;再匯入一次不重複(內容相同 Skipped),改了才 Updated
func TestImportExternalIdempotent(t *testing.T) {
	svc, _, _, boss := impEnv(t)
	it := extIssue("A-1")
	it.Labels = []string{" jira ", "JIRA", "", "bug"}
	r, err := svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{it}, extOpt())
	if err != nil || r.Created != 1 || r.Comments != 1 || len(r.Errors) != 0 {
		t.Fatal(r, err)
	}
	got := extByLink(t, svc, boss, it.ExternalLink)
	if got.Title != it.Title || !got.CreatedAt.Equal(extTime(1).Time) || !got.UpdatedAt.Equal(extTime(2).Time) || got.Status != "open" || got.Key == "" {
		t.Fatalf("%+v", got)
	}
	if strings.Join(got.Labels, ",") != "jira,bug" {
		t.Fatal("標籤要整理", got.Labels)
	}
	r, err = svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{it}, extOpt())
	if err != nil || r.Created != 0 || r.Updated != 0 || r.Skipped != 1 {
		t.Fatal(r, err)
	}
	it.Title, it.Status, it.ClosedAt = "新標題", "closed", nil
	it.UpdatedAt = extTime(9)
	r, err = svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{it}, extOpt())
	if err != nil || r.Updated != 1 || r.Created != 0 {
		t.Fatal(r, err)
	}
	l := allIssues(t, svc, boss, "o1")
	if len(l) != 1 {
		t.Fatal("不該重複", len(l))
	}
	if l[0].Title != "新標題" || l[0].Status != "closed" || l[0].ClosedAt == nil || l[0].Key != got.Key || l[0].ID != got.ID {
		t.Fatalf("%+v", l[0])
	}
}

// 匯入的留言整批取代(外部刪掉的消失),人在 omixor 留的留言保留
func TestImportExternalCommentsReplaced(t *testing.T) {
	svc, _, _, boss := impEnv(t)
	alice := alice0(t, svc)
	it := extIssue("A-1")
	it.Comments = append(it.Comments, service.ExternalComment{ExternalID: "2", Author: "alice@x", At: extTime(4), Text: "第二則"})
	if _, err := svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{it}, extOpt()); err != nil {
		t.Fatal(err)
	}
	cur := extByLink(t, svc, boss, it.ExternalLink)
	if _, err := svc.AddIssueComment(alice, "o1", cur.ID, service.CommentInput{Text: "我自己的留言"}); err != nil {
		t.Fatal(err)
	}
	it.Comments = []service.ExternalComment{{ExternalID: "2", Author: "alice@x", At: extTime(4), Text: "第二則(改過)"},
		{ExternalID: "3", Author: "alice@x", At: extTime(5), Text: "第三則"}}
	r, err := svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{it}, extOpt())
	if err != nil || r.Updated != 1 {
		t.Fatal(r, err)
	}
	got := extByLink(t, svc, boss, it.ExternalLink)
	var ids []string
	texts := map[string]string{}
	for _, c := range got.Comments {
		ids = append(ids, c.ID[:min(5, len(c.ID))])
		texts[c.ID] = c.Text
	}
	if len(got.Comments) != 3 || texts["jira-2"] != "第二則(改過)" || texts["jira-3"] == "" || texts["jira-1"] != "" {
		t.Fatalf("%v %v", ids, texts)
	}
	manual := 0
	for _, c := range got.Comments {
		if !strings.HasPrefix(c.ID, "jira-") && c.Text == "我自己的留言" {
			manual++
		}
	}
	if manual != 1 {
		t.Fatal("本機留言要保留", got.Comments)
	}
}

// 署名:email 對到成員;對不上落到幽靈 actor(同字串同一個,不建使用者);伺服器管理員也一樣
func TestImportExternalActors(t *testing.T) {
	svc, st, root, boss := impEnv(t)
	for _, p := range []*model.Principal{boss, root} {
		a, b := extIssue("A-"+p.User.ID), extIssue("B-"+p.User.ID)
		b.Author = "Stranger Z"
		if _, err := svc.ImportExternalIssues(p, "o1", []service.ExternalIssue{a, b}, extOpt()); err != nil {
			t.Fatal(err)
		}
		alice, err := st.UserByID("u2")
		if err != nil {
			t.Fatal(err)
		}
		ia, _ := st.ResolveIssueID("o1", extByLink(t, svc, boss, a.ExternalLink).ID)
		ga, _ := st.GetIssue("o1", ia)
		if ga.CreatedBy != alice.ActorID {
			t.Fatalf("email 要對到成員:%s vs %s", ga.CreatedBy, alice.ActorID)
		}
		ib, _ := st.GetIssue("o1", extByLink(t, svc, boss, b.ExternalLink).ID)
		if !strings.HasPrefix(ib.CreatedBy, "sys_legacy_i") || ib.Comments[0].Author != ga.Comments[0].Author || !strings.HasPrefix(ga.Comments[0].Author, "sys_legacy_i") {
			t.Fatalf("要落到幽靈:%s %v", ib.CreatedBy, ga.Comments)
		}
	}
	us, _ := st.ListUsers()
	for _, u := range us {
		if strings.Contains(u.Email, "Stranger") || strings.Contains(u.Email, "Outsider") {
			t.Fatal("不該建使用者", u)
		}
	}
}

func TestImportExternalLimitsAndErrors(t *testing.T) {
	svc, _, _, boss := impEnv(t)
	many := make([]service.ExternalIssue, service.ExternalImportMaxItems+1)
	for i := range many {
		many[i] = extIssue("M-1")
	}
	if _, err := svc.ImportExternalIssues(boss, "o1", many, extOpt()); !isCode(err, 400) {
		t.Fatal(err)
	}
	big := extIssue("A-1")
	big.Body = strings.Repeat("x", service.ExternalImportMaxBody+1)
	if _, err := svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{big}, extOpt()); !isCode(err, 400) || !strings.Contains(err.Error(), "內文") {
		t.Fatal(err)
	}
	if _, err := svc.ImportExternalIssues(boss, "o1", nil, extOpt()); !isCode(err, 400) {
		t.Fatal(err)
	}
	if _, err := svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{extIssue("A-1")}, service.ExternalImportOptions{}); !isCode(err, 400) {
		t.Fatal("沒有前綴要 400", err)
	}
	// 單筆問題:其他筆照常
	noLink, noTitle, dup := extIssue("N-1"), extIssue("N-2"), extIssue("OK-1")
	noLink.ExternalLink, noTitle.Title = "", " "
	badAtt := extIssue("N-3")
	badAtt.AttachmentIDs = []string{"../x"}
	r, err := svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{noLink, noTitle, extIssue("OK-1"), dup, badAtt}, extOpt())
	if err != nil || r.Created != 1 || len(r.Errors) != 4 || r.Errors[0].Index != 0 || r.Errors[3].Index != 4 {
		t.Fatalf("%+v %v", r, err)
	}
}

// 附件 id 只計數;專案:放進受限專案、不存在的專案記錯誤;受限專案的 Issue 非成員看不到
func TestImportExternalProjectAndAttachments(t *testing.T) {
	svc, _, _, boss := impEnv(t)
	alice := alice0(t, svc)
	sec, err := svc.CreateProject(boss, "o1", service.ProjectInput{Name: "機密", Key: "SEC", Restricted: true})
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := extIssue("S-1"), extIssue("S-2"), extIssue("S-3")
	a.Project, b.Project = sec.ID, "PRJ-99"
	a.AttachmentIDs = []string{strings.Repeat("a", 32) + ".png"}
	r, err := svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{a, b, c}, extOpt())
	if err != nil || r.Created != 2 || r.Attachments != 1 || len(r.Errors) != 1 || r.Errors[0].Index != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if got := extByLink(t, svc, boss, a.ExternalLink); got.Project != sec.ID || !strings.HasPrefix(got.Key, "SEC-") {
		t.Fatalf("%+v", got)
	}
	l, err := svc.ListIssues(alice, "o1")
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range l {
		if i.Link == a.ExternalLink {
			t.Fatal("非成員不該看到受限專案的 Issue")
		}
	}
	// 重匯入已存在的受限專案 Issue:不搬專案
	a.Project, a.Title = "", "改"
	if r, err = svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{a}, extOpt()); err != nil || r.Updated != 1 {
		t.Fatal(r, err)
	}
	if extByLink(t, svc, boss, a.ExternalLink).Project != sec.ID {
		t.Fatal("專案不該被動")
	}
}

// 在垃圾桶裡的:記錯誤、不重建
func TestImportExternalTrashed(t *testing.T) {
	svc, _, _, boss := impEnv(t)
	it := extIssue("T-1")
	if _, err := svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{it}, extOpt()); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteIssue(boss, "o1", extByLink(t, svc, boss, it.ExternalLink).ID); err != nil {
		t.Fatal(err)
	}
	r, err := svc.ImportExternalIssues(boss, "o1", []service.ExternalIssue{it}, extOpt())
	if err != nil || r.Created != 0 || len(r.Errors) != 1 {
		t.Fatal(r, err)
	}
}

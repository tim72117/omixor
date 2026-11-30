package jira_test

import (
	"strings"
	"testing"

	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/modules/jira"
)

// 註冊:功能 development.jira 排在開發進度的分頁裡、預設開;網頁宣告的路由(讀寫分類)與畫面能力;不含憑證與機密類字樣
func TestModuleRegistered(t *testing.T) {
	if !module.Has(jira.ModuleID) {
		t.Fatal("模組沒註冊")
	}
	f, ok := model.FeatureByKey("development.jira")
	if !ok || f.Parent != "development" || !f.Default || f.Experimental || f.Edition != model.EditionStable {
		t.Fatalf("%+v %v", f, ok)
	}
	var m module.Module
	for _, x := range module.All() {
		if x.ID == jira.ModuleID {
			m = x
		}
	}
	if m.Web == nil || len(m.Web.Routes) != 4 {
		t.Fatalf("網頁路由:%+v", m.Web)
	}
	want := map[string]module.WebKind{
		"GET /api/orgs/{org}/integrations/jira/settings": module.WebRead, "GET /api/orgs/{org}/integrations/jira/projects": module.WebRead,
		"POST /api/orgs/{org}/integrations/jira/settings": module.WebWrite, "POST /api/orgs/{org}/integrations/jira/import": module.WebWrite,
	}
	for _, r := range m.Web.Routes {
		if k, ok := want[r.Pattern]; !ok || k != r.Kind {
			t.Errorf("路由 %s Kind %v", r.Pattern, r.Kind)
		}
		if strings.Contains(strings.ToLower(r.Pattern), "credential") {
			t.Errorf("憑證路由不在模組宣告:%s", r.Pattern)
		}
	}
	if got := m.Web.Caps.Tabs["development"]; len(got) != 1 || got[0] != "jira" || len(m.Web.Caps.Sections) != 0 {
		t.Fatalf("畫面能力:%+v", m.Web.Caps)
	}
	e := newEnv(t, newNet())
	code, out := e.do(e.alice, "GET", "/api/modules", "")
	if code != 200 || !strings.Contains(out, `"id":"jira"`) || !strings.Contains(out, `"development.jira"`) {
		t.Fatalf("GET /api/modules:%d %s", code, out)
	}
}

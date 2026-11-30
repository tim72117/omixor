package service_test

import (
	"strings"
	"testing"

	"omixor-core/model"
	"omixor-core/service"
)

// 顯示用的範本:權限同讀文件;只找文件所在專案與未分專案的,受限專案的範本不會套到別處
func TestDocTemplateVisibility(t *testing.T) {
	e := newREnv(t)
	add := func(project, section, body string) *model.CabinetDoc {
		t.Helper()
		d, err := e.svc.CreateDoc(e.boss, "o1", service.DocInput{Project: project, Section: section, Title: "t", Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	tpl := func(mark string) string {
		return "---\nkind: template\nfor: note\n---\n```html\n<i>" + mark + "</i>\n```\n```css\ni{}\n```"
	}
	const note = "---\nkind: note\n---\n# n"
	orgNote := add("", e.orgDoc.Section, note)
	secNote := add(e.sec.ID, e.secDoc.Section, note)
	appNote := add(e.app.ID, e.appDoc.Section, note)

	if v, err := e.svc.GetDocTemplate(e.alice, "o1", orgNote.ID); v != nil || err != nil {
		t.Fatalf("沒有範本:%v %v", v, err)
	}
	add(e.sec.ID, e.secDoc.Section, tpl("機密版面"))
	// 受限專案的範本只給那個專案的文件,不套到未分專案與別的專案
	for _, id := range []string{orgNote.ID, appNote.ID} {
		if v, err := e.svc.GetDocTemplate(e.boss, "o1", id); v != nil || err != nil {
			t.Fatalf("%s 不該套到受限專案的範本:%+v %v", id, v, err)
		}
	}
	if v, err := e.svc.GetDocTemplate(e.bob, "o1", secNote.ID); err != nil || v == nil || !strings.Contains(v.HTML, "機密版面") || v.CSS != "i{}" {
		t.Fatalf("專案成員:%+v %v", v, err)
	}
	// 看不到文件的人和不存在一樣 404
	for name, p := range map[string]*model.Principal{"alice": e.alice, "pm": e.pm} {
		if v, err := e.svc.GetDocTemplate(p, "o1", secNote.ID); v != nil || code(err) != 404 {
			t.Fatalf("%s:%+v %v", name, v, err)
		}
	}
	if v, err := e.svc.GetDocTemplate(e.eve, "o1", orgNote.ID); v != nil || err == nil {
		t.Fatalf("別的組織:%+v %v", v, err)
	}
	// 專案的文件也用得到未分專案的範本
	add("", e.orgDoc.Section, tpl("組織版面"))
	if v, err := e.svc.GetDocTemplate(e.alice, "o1", appNote.ID); err != nil || v == nil || !strings.Contains(v.HTML, "組織版面") {
		t.Fatalf("未分專案的範本:%+v %v", v, err)
	}
}

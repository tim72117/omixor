package visitors_test

import "testing"

// 網址換了主機要刪掉舊 token;只改大小寫或結尾斜線保留
func TestSettingsHostChangeDropsCredential(t *testing.T) {
	e, boss, _ := newEnv(t, true)
	e.setup(boss)
	save := func(body string) {
		t.Helper()
		code, out := e.as(boss, "POST", o1+"settings", body)
		e.want(200, code, out, "改設定")
	}
	stored := func() bool {
		_, err := e.st.GetOrgSecret("o1", "visitors")
		return err == nil
	}

	save(`{"baseUrl":"HTTPS://SITE.example.com/"}`)
	save(`{"name":"改名"}`)
	if !stored() {
		t.Fatal("主機沒變不該刪憑證")
	}
	save(`{"baseUrl":"https://other.example.com"}`)
	if stored() {
		t.Fatal("換主機要刪憑證")
	}
	e.as(boss, "GET", o1+"overview", "")
	if e.site.contacted("other.example.com") {
		t.Fatal("舊 token 不能送到新主機")
	}

	// 清掉網址也算換(否則清掉再填別台就繞過了)
	save(`{"baseUrl":"` + siteBase + `"}`)
	code, out := e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(200, code, out, "重存憑證")
	save(`{"baseUrl":""}`)
	if stored() {
		t.Fatal("清掉網址要刪憑證")
	}
}

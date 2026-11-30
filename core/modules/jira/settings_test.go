package jira_test

import (
	"strings"
	"testing"

	"omixor-core/modules/jira"
)

func TestNormalizeBaseURL(t *testing.T) {
	cases := map[string]string{
		"your-team.atlassian.net":                          "https://your-team.atlassian.net",
		"https://your-team.atlassian.net/browse/EDU-1":     "https://your-team.atlassian.net",
		"https://Jira.Corp.Test:8443/jira/browse/EDU-1/":   "https://jira.corp.test:8443/jira",
		"https://jira.corp.test/secure/Dashboard.jspa?x=1": "https://jira.corp.test",
		"  https://jira.corp.test/  ":                      "https://jira.corp.test",
	}
	for in, want := range cases {
		if got, err := jira.NormalizeBaseURL(in, nil); err != nil || got != want {
			t.Errorf("%q → %q %v,要 %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "http://jira.corp.test", "https://u:p@jira.corp.test", "https://127.0.0.1", "https://10.0.0.5/jira",
		"https://localhost", "ftp://x.test", "https://", "https://[::1]"} {
		if got, err := jira.NormalizeBaseURL(bad, nil); err == nil {
			t.Errorf("%q 要拒絕,得到 %q", bad, got)
		}
	}
	// 維運者放行的主機(內網 IP 直接寫也要在名單內)
	if got, err := jira.NormalizeBaseURL("https://10.0.0.5/jira", []string{"10.0.0.5"}); err != nil || got != "https://10.0.0.5/jira" {
		t.Errorf("放行:%q %v", got, err)
	}
}

// 設定的權限:成員讀、管理員改;非成員、角色憑證、OAuth、沒登入都不行;錯誤與回應不含機密
func TestSettingsAuthz(t *testing.T) {
	e := newEnv(t, newNet())
	// 沒存過
	code, out := e.do(e.alice, "GET", o1+"/settings", "")
	if code != 200 || result(t, out)["saved"] != false || result(t, out)["baseUrl"] != "" {
		t.Fatalf("沒存過:%d %s", code, out)
	}
	body := `{"baseUrl":"https://` + cloudHost + `/browse/EDU-1","email":"` + cloudEmail + `"}`
	if code, _ = e.do(e.alice, "POST", o1+"/settings", body); code != 403 {
		t.Fatalf("成員改設定要 403:%d", code)
	}
	if code, _ = e.do(e.carol, "POST", o1+"/settings", body); code != 403 {
		t.Fatalf("別的組織的人改設定要 403:%d", code)
	}
	if code, _ = e.do(e.carol, "GET", o1+"/settings", ""); code != 403 {
		t.Fatalf("非成員讀要 403:%d", code)
	}
	code, out = e.do(e.boss, "POST", o1+"/settings", body)
	r := result(t, out)
	if code != 200 || r["baseUrl"] != "https://"+cloudHost || r["isCloud"] != true || r["saved"] != true || r["email"] != cloudEmail {
		t.Fatalf("管理員設定:%d %s", code, out)
	}
	code, out = e.do(e.alice, "GET", o1+"/settings", "")
	if code != 200 || result(t, out)["baseUrl"] != "https://"+cloudHost {
		t.Fatalf("成員讀:%d %s", code, out)
	}
	for _, bad := range []string{`{"baseUrl":"http://jira.corp.test"}`, `{"baseUrl":""}`, `{"baseUrl":"https://x.test","email":"a:b"}`, `{"baseUrl":"https://127.0.0.1"}`} {
		if code, out = e.do(e.boss, "POST", o1+"/settings", bad); code != 400 {
			t.Fatalf("%s 要 400:%d %s", bad, code, out)
		}
	}
	// 角色憑證、OAuth、沒登入
	for _, c := range []struct{ name, auth string }{{"角色憑證", e.agentAuth}, {"OAuth", e.oauthTok}, {"沒登入", ""}} {
		for _, rt := range []struct{ method, path string }{{"GET", "/settings"}, {"POST", "/settings"}, {"GET", "/projects"}, {"POST", "/import"}} {
			code, out := e.as(c.auth, rt.method, o1+rt.path, body)
			if code != 401 && code != 403 {
				t.Fatalf("%s %s %s 要被擋:%d %s", c.name, rt.method, rt.path, code, out)
			}
		}
	}
	if strings.Contains(out, "token") {
		t.Fatalf("設定回應不該提到 token:%s", out)
	}
}

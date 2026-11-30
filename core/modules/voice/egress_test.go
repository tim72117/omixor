package voice_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"omixor-core/egress"
	"omixor-core/modules/voice"
)

// 對外連線的守門(用真的 transport:SSRF 檢查),不是 helpers_test.go 的假 transport。LookupHost 把網站主機名稱指到內網位址。

func realClient(hostIP string) func(egress.Options) (*http.Client, error) {
	return func(o egress.Options) (*http.Client, error) {
		o.Transport = nil
		o.LookupHost = func(_ context.Context, host string) ([]string, error) { return []string{hostIP}, nil }
		return egress.NewRealClient(o)
	}
}

// 網站解析到內網位址、維運沒放行:設定存得了(只檢查 https),但驗證與發佈都被擋(502,說明是非公開位址),token 不外洩
func TestPrivateAddressBlocked(t *testing.T) {
	e, boss, _ := newEnv(t)
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "169.254.169.254", "192.168.1.9", "::1"} {
		voice.UseTestConfig(t, voice.Config{}, nil, realClient(ip))
		code, out := e.as(boss, "POST", o1+"settings", `{"baseUrl":"https://intranet.example.com"}`)
		e.want(200, code, out, "設定網址")
		code, out = e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
		e.want(502, code, out, "驗證 "+ip)
		if !strings.Contains(out, "non-public address") {
			t.Fatalf("%s:要說明是非公開位址:%s", ip, out)
		}
		if _, err := e.st.GetOrgSecret("o1", "voice"); err == nil {
			t.Fatal("被擋不能存憑證")
		}
	}
	// 憑證已存好(用假網站)之後網站換成內網位址:發佈也被擋,工作維持 review
	voice.UseTestConfig(t, voice.Config{}, e.site, nil)
	e.setup(boss)
	id := e.doneJob(boss, script1, voiceFile(script1, 1, ""))
	voice.UseTestConfig(t, voice.Config{}, nil, realClient("10.0.0.5"))
	code, out := e.browser(e.web(boss), "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(502, code, out, "發佈到內網位址")
	if !strings.Contains(out, "non-public address") {
		t.Fatalf("要說明是非公開位址:%s", out)
	}
	_, out = e.as(boss, "GET", o1+"jobs/"+id, "")
	if result(t, out)["state"] != "review" {
		t.Fatalf("要維持 review:%s", out)
	}
}

// 網站轉址到別的主機:不跟(憑證不外流);非 2xx 一律當失敗
func TestRedirectToOtherHostBlocked(t *testing.T) {
	e, boss, _ := newEnv(t)
	e.setup(boss)
	id := e.doneJob(boss, script1, voiceFile(script1, 1, ""))
	e.site.putStatus = 302
	code, out := e.browser(e.web(boss), "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(502, code, out, "轉址")
	for _, h := range e.site.hosts {
		if h != siteHost {
			t.Fatalf("不該連到別的主機:%s", h)
		}
	}
}

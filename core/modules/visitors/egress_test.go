package visitors_test

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omixor-core/egress"
	"omixor-core/modules/visitors"
)

// 對外連線的守門(用真的 transport:SSRF 檢查、自訂 CA、主機例外),不是 helpers_test.go 的假 transport。
// LookupHost 把網站主機名稱指到本機測試伺服器。

// realClient 用真的 transport 建 client;hostIP 是名稱要解析成的位址
func realClient(hostIP string) func(egress.Options) (*http.Client, error) {
	return func(o egress.Options) (*http.Client, error) {
		o.Transport = nil
		o.LookupHost = func(_ context.Context, host string) ([]string, error) { return []string{hostIP}, nil }
		return egress.NewRealClient(o)
	}
}

// 網站解析到內網位址、維運沒放行:設定存得了(只檢查 https),但驗證與讀取都被擋(502,說明是非公開位址),token 不外洩
func TestPrivateAddressBlocked(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "169.254.169.254", "192.168.1.9", "::1"} {
		visitors.UseTestConfig(t, visitors.Config{}, nil, realClient(ip))
		code, out := e.as(boss, "POST", o1+"settings", `{"baseUrl":"https://intranet.example.com"}`)
		e.want(200, code, out, "設定網址")
		code, out = e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
		e.want(502, code, out, "驗證 "+ip)
		if !strings.Contains(out, "non-public address") {
			t.Fatalf("%s:要說明是非公開位址:%s", ip, out)
		}
		if _, err := e.st.GetOrgSecret("o1", "visitors"); err == nil {
			t.Fatal("被擋不能存憑證")
		}
	}
	// 已經存好憑證(用假網站)之後網站換成內網位址:讀取也被擋
	visitors.UseTestConfig(t, visitors.Config{}, e.site, nil)
	e.setup(boss)
	visitors.UseTestConfig(t, visitors.Config{}, nil, realClient("10.0.0.5"))
	code, out := e.as(alice, "GET", o1+"overview?range=7d", "")
	e.want(502, code, out, "讀取內網位址")
}

// 維運放行主機名稱 + 自訂 CA:連得上;沒放行或沒給 CA 都不行;憑證只送到那一台主機
func TestAllowedHostAndCA(t *testing.T) {
	var gotAuth string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth != "Bearer "+siteToken {
			http.Error(w, `{"error":"unauthorized"}`, 401)
			return
		}
		w.Write([]byte(`{"users":3}`))
	}))
	defer srv.Close()
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(srv.URL)
	base := "https://example.com:" + u.Port() // httptest 的憑證涵蓋 example.com

	e, boss, alice := newEnv(t, true)
	code, out := e.as(boss, "POST", o1+"settings", `{"baseUrl":"`+base+`"}`)
	e.want(200, code, out, "設定網址")

	try := func(c visitors.Config) (int, string) {
		visitors.UseTestConfig(t, c, nil, realClient("127.0.0.1"))
		return e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
	}
	if code, out = try(visitors.Config{AllowedHosts: []string{"example.com"}}); code != 502 || !strings.Contains(out, "TLS certificate") {
		t.Fatalf("放行主機但沒有 CA:%d %s", code, out)
	}
	if code, out = try(visitors.Config{CAFile: caFile}); code != 502 || !strings.Contains(out, "non-public address") {
		t.Fatalf("有 CA 但沒放行主機:%d %s", code, out)
	}
	if code, out = try(visitors.Config{AllowedHosts: []string{"example.com"}, CAFile: caFile}); code != 200 {
		t.Fatalf("放行主機 + CA:%d %s", code, out)
	}
	if gotAuth != "Bearer "+siteToken {
		t.Fatal("要帶 token")
	}
	code, out = e.as(alice, "GET", o1+"overview", "")
	e.want(200, code, out, "讀取")
	if r := result(t, out); r["users"] != 3.0 {
		t.Fatalf("%s", out)
	}
}

// 網站轉址到別的主機:不跟(憑證不外流)
func TestRedirectToOtherHostBlocked(t *testing.T) {
	e, boss, _ := newEnv(t, true)
	e.setup(boss)
	e.site.set(302, map[string]string{"Location": "https://evil.example.net/steal"}, "")
	// 假 transport 不會跟轉址,所以直接看:驗證不會把 302 當成功(非 2xx → 502)
	code, out := e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(502, code, out, "轉址")
	if e.site.contacted("evil.example.net") {
		t.Fatal("不該連到轉址的主機")
	}
}

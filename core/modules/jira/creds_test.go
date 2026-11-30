package jira_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"omixor-core/egress"
	"omixor-core/orgcreds"
	"omixor-core/store"
)

// 憑證種類 jira:登記、method、輸入檢查、驗證(成功、401、轉址到別的主機、內網位址)、換網址刪憑證

func TestKindRegistered(t *testing.T) {
	k, ok := orgcreds.KindByID("jira")
	if !ok || k.Label != "Jira" || len(k.Methods) != 2 || k.Methods[0] != "basic" || k.Methods[1] != "pat" {
		t.Fatalf("%+v %v", k, ok)
	}
	if _, _, err := k.Parse("basic", orgcreds.CredentialInput{Method: "basic", Token: "no-colon-token-value"}); err == nil {
		t.Fatal("basic 沒有 email:token 要擋")
	}
	if _, _, err := k.Parse("basic", orgcreds.CredentialInput{Method: "basic", Token: ":tokenonly"}); err == nil {
		t.Fatal("basic 沒有帳號要擋")
	}
	if secret, hint, err := k.Parse("basic", orgcreds.CredentialInput{Method: "basic", Token: cloudEmail + ":" + cloudToken}); err != nil || secret != cloudEmail+":"+cloudToken || hint != cloudToken[len(cloudToken)-4:] {
		t.Fatalf("%q %q %v", secret, hint, err)
	}
	if _, _, err := k.Parse("pat", orgcreds.CredentialInput{Method: "pat", Token: dcToken}); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyOK(t *testing.T) {
	cloud := newFake(cloudHost, true, cloudBasic)
	n := newNet(cloud)
	e := newEnv(t, n)
	// 網址還沒設定:不能存憑證
	code, out := e.do(e.boss, "POST", credPath, `{"method":"basic","token":"`+cloudEmail+":"+cloudToken+`"}`)
	if code != 400 || !strings.Contains(out, "Jira URL") || n.contacted(cloudHost) {
		t.Fatalf("沒設網址:%d %s", code, out)
	}
	e.setup("https://"+cloudHost, "basic", cloudEmail+":"+cloudToken)
	code, out = e.do(e.alice, "GET", "/api/orgs/o1/integrations/credentials", "")
	if code != 200 || !strings.Contains(out, `"kind":"jira"`) || !strings.Contains(out, `"account":"Boss"`) || !strings.Contains(out, `"method":"basic"`) {
		t.Fatalf("成員讀狀態:%d %s", code, out)
	}
	noSecrets(t, "狀態", out)
	if !n.sawAuth(cloudHost, "Basic") || n.sawAuth(evilHost, "Basic") {
		t.Fatal("憑證只該送到 Jira")
	}
	// 重新驗證
	if code, out = e.do(e.boss, "POST", credPath+"/test", ""); code != 200 {
		t.Fatalf("重新驗證:%d %s", code, out)
	}
	// 成員不能設定
	if code, _ = e.do(e.alice, "POST", credPath, `{"method":"pat","token":"`+dcToken+`"}`); code != 403 {
		t.Fatalf("成員存憑證要 403:%d", code)
	}
}

func TestVerifyRejectedAndDC(t *testing.T) {
	dc := newFake(dcHost, false, "Bearer "+dcToken)
	dc.prefix = "/jira"
	e := newEnv(t, newNet(dc))
	e.do(e.boss, "POST", o1+"/settings", `{"baseUrl":"https://`+dcHost+`/jira"}`)
	// 錯的 token:401 → 驗證被拒、不存、回應沒有 token
	code, out := e.do(e.boss, "POST", credPath, `{"method":"pat","token":"WrongPersonalTokenValue0123456789"}`)
	if code != 400 || !strings.Contains(out, "rejected") || strings.Contains(out, "WrongPersonalToken") {
		t.Fatalf("壞 token:%d %s", code, out)
	}
	if _, err := e.st.GetOrgSecret("o1", "jira"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("驗證失敗不該存")
	}
	// 網址帶 context path(/jira):驗證打 <網址>/rest/api/2/myself
	dc.mu.Lock()
	dc.hits = map[string]int{}
	dc.mu.Unlock()
	code, out = e.do(e.boss, "POST", credPath, `{"method":"pat","token":"`+dcToken+`"}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if dc.hit("/jira/rest/api/2/myself") != 1 {
		t.Fatalf("要打 context path 底下:%v", dc.hits)
	}
}

// 驗證的請求被轉址到別的主機:擋下,憑證不會送過去
func TestVerifyRedirectToOtherHostBlocked(t *testing.T) {
	cloud := newFake(cloudHost, true, cloudBasic)
	n := newNet(cloud, &fakeJira{host: "redir.example", auth: "x", hits: map[string]int{}})
	e := newEnv(t, redirectNet{n})
	e.do(e.boss, "POST", o1+"/settings", `{"baseUrl":"https://`+cloudHost+`"}`)
	code, out := e.do(e.boss, "POST", credPath, `{"method":"basic","token":"`+cloudEmail+":"+cloudToken+`"}`)
	if code < 400 || !strings.Contains(out, "redirected to a host that is not allowed") {
		t.Fatalf("轉址要擋:%d %s", code, out)
	}
	noSecrets(t, "轉址", out)
	if n.contacted(evilHost) {
		t.Fatal("不該連到轉址的主機")
	}
	if _, err := e.st.GetOrgSecret("o1", "jira"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("驗證失敗不該存")
	}
}

// 打到 Jira 的請求一律轉址到 evil.example 的網路
type redirectNet struct{ *net }

func (r redirectNet) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() == cloudHost {
		r.net.mu.Lock()
		r.net.hosts = append(r.net.hosts, cloudHost)
		r.net.mu.Unlock()
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://" + evilHost + "/steal"}}, Body: http.NoBody, Request: req}, nil
	}
	return r.net.RoundTrip(req)
}

// 設定的網址解析到內網位址:真的 client 在連線當下擋下(不是先解析再連);憑證不存
func TestVerifyPrivateAddressBlocked(t *testing.T) {
	e := newEnv(t, newNet())
	code, out := e.do(e.boss, "POST", o1+"/settings", `{"baseUrl":"https://jira.internal.test"}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	real, err := egress.NewRealClient(egress.Options{LookupHost: func(context.Context, string) ([]string, error) { return []string{"10.1.2.3"}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	k, _ := orgcreds.KindByID("jira")
	_, err = k.Verify(context.Background(), orgcreds.VerifyEnv{Org: "o1", Svc: e.svc, Doer: real}, orgcreds.Cred{Kind: "jira", Method: "pat", Secret: dcToken})
	if !errors.Is(err, egress.ErrBlockedAddress) || strings.Contains(err.Error(), dcToken) {
		t.Fatalf("內網位址要擋:%v", err)
	}
	// 維運者放行該主機名稱就連得到(這裡只確認不是 ErrBlockedAddress)
	allowed, _ := egress.NewRealClient(egress.Options{AllowedHosts: []string{"jira.internal.test"},
		LookupHost: func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }})
	_, err = k.Verify(context.Background(), orgcreds.VerifyEnv{Org: "o1", Svc: e.svc, Doer: allowed}, orgcreds.Cred{Kind: "jira", Method: "pat", Secret: dcToken})
	if errors.Is(err, egress.ErrBlockedAddress) {
		t.Fatalf("放行的主機不該被擋:%v", err)
	}
}

// 網址換了就刪掉已存的憑證(不然下一次讀取會把它送去新的主機);網址沒變不動
func TestChangingURLDeletesCredential(t *testing.T) {
	cloud := newFake(cloudHost, true, cloudBasic)
	e := newEnv(t, newNet(cloud))
	e.setup("https://"+cloudHost, "basic", cloudEmail+":"+cloudToken)
	// 同一個網址(寫法不同:帶畫面網址、尾巴的 /)→ 正規化後一樣,憑證留著
	if code, out := e.do(e.boss, "POST", o1+"/settings", `{"baseUrl":"`+cloudHost+`/browse/EDU-1/","email":"x@acme.test"}`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if _, err := e.st.GetOrgSecret("o1", "jira"); err != nil {
		t.Fatalf("網址沒變憑證要留著:%v", err)
	}
	code, out := e.do(e.boss, "POST", o1+"/settings", `{"baseUrl":"https://other.atlassian.net"}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if _, err := e.st.GetOrgSecret("o1", "jira"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("網址換了要刪憑證:%v", err)
	}
}

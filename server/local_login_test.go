package server

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"omixor-core/connectflow"
	"omixor-core/module"
)

// omixor-local 真的啟動起來有和 server 同一套的瀏覽器登入:status 列出方式、沒登入讀不到、evoleap 登入成本機使用者
func TestRunLocalBrowserLogin(t *testing.T) {
	connectflow.UsePublicURL(t, "") // runLocal 會改全域的對外網址,結束時還原
	f := newFakeEvoleap(t)
	f.meUser = map[string]any{"id": "ev-me", "email": "me@x.test", "name": "Me", "google": true}
	env := envMap(map[string]string{
		"OMIXOR_DATA_DIR": t.TempDir(), "OMIXOR_ADDR": "127.0.0.1:0", "OMIXOR_DATABASE_URL": testDB(t), "OMIXOR_LOCAL_USER": "me@x.test",
		"OMIXOR_UI_DIR": testUIDir(t), "EVOLEAP_URL": f.srv.URL, "OMIXOR_EVOLEAP_CONSOLE": tConsole,
		"OMIXOR_LDAP_URL": "ldap://127.0.0.1:1", "OMIXOR_LDAP_USER_DN_TEMPLATE": "uid=%s,dc=x",
	})
	pr, pw := io.Pipe()
	stop := make(chan struct{})
	res := make(chan error, 1)
	go func() { res <- runLocal(nil, env, pw, io.Discard, stop); pw.Close() }()
	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		t.Fatal(err, <-res)
	}
	go func() { _, _ = io.Copy(io.Discard, pr) }()
	defer func() {
		close(stop)
		select {
		case <-res:
		case <-time.After(10 * time.Second):
			t.Error("沒有結束")
		}
	}()
	base := strings.TrimSpace(strings.TrimPrefix(line, "OMIXOR_LOCAL_READY "))
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string, cookies ...*http.Cookie) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", base+path, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r, string(b)
	}
	cookie := func(r *http.Response, name string) *http.Cookie {
		t.Helper()
		for _, c := range r.Cookies() {
			if c.Name == name && c.Value != "" {
				return c
			}
		}
		t.Fatal("沒有 cookie", name, r.StatusCode, r.Header)
		return nil
	}
	var st struct {
		LoggedIn bool     `json:"loggedIn"`
		Methods  []string `json:"methods"`
	}
	_, body := get("/api/auth/web/status")
	if err := json.Unmarshal([]byte(body), &st); err != nil || st.LoggedIn || strings.Join(st.Methods, ",") != "evoleap,ldap" {
		t.Fatal(body, err)
	}
	if r, _ := get("/api/orgs"); r.StatusCode != 401 {
		t.Fatal("沒登入要 401", r.StatusCode)
	}
	r, _ := get("/api/auth/web/evoleap/start")
	binding := cookie(r, webLoginCookie)
	loc, err := url.Parse(r.Header.Get("Location"))
	if err != nil || r.StatusCode != 303 {
		t.Fatal(r.StatusCode, err)
	}
	r, _ = get("/api/auth/web/evoleap/callback?id="+loc.Query().Get("id")+"&code=c1", binding)
	session := cookie(r, webSessionCookie)
	if r, body = get("/api/orgs", session); r.StatusCode != 200 || !strings.Contains(body, `"id":"default"`) {
		t.Fatal("登入後是本機使用者,看得到預設組織", r.StatusCode, body)
	}
	// 瀏覽器授權(GitHub / GitLab / Google、Meta 同一個 connectflow)的回呼網址是啟動後才決定的對外網址
	if module.Has("integrations") {
		r, body = get("/api/orgs/default/integrations/connect/github", session)
		if r.StatusCode != 200 || !strings.Contains(body, `"available":true`) || !strings.Contains(body, base+"/api/integrations/github/oauth/callback") {
			t.Fatal("瀏覽器授權要能用", r.StatusCode, body)
		}
	}
}

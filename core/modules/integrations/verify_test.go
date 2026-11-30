package integrations_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"omixor-core/modules/integrations"
)

// 真的 GitHub、GitLab 驗證(假的 Doer 代替網路)

type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

func reply(status int, body string, h ...string) *http.Response {
	r := &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	for i := 0; i+1 < len(h); i += 2 {
		r.Header.Set(h[i], h[i+1])
	}
	return r
}

func TestGitHubVerifier(t *testing.T) {
	var seen *http.Request
	respond := func(r *http.Response, err error) doerFunc {
		return func(req *http.Request) (*http.Response, error) { seen = req; return r, err }
	}
	v := func(d doerFunc) integrations.Verifier { return integrations.DefaultVerifiers(d)["github"] }
	c := integrations.Cred{Kind: "github", Method: "pat", Secret: tok}
	ctx := context.Background()

	id, err := v(respond(reply(200, `{"login":"octocat"}`, "X-OAuth-Scopes", "repo, read:org"), nil)).Verify(ctx, c, "")
	if err != nil || id.Account != "octocat" || len(id.Scopes) != 2 || id.Scopes[1] != "read:org" {
		t.Fatalf("%+v %v", id, err)
	}
	if seen.URL.String() != "https://api.github.com/user" || seen.Header.Get("Authorization") != "Bearer "+tok || strings.Contains(seen.URL.String(), tok) {
		t.Fatalf("請求不對:%v %v", seen.URL, seen.Header)
	}
	for status, want := range map[int]int{401: 400, 403: 400, 500: 502, 404: 502} {
		_, err := v(respond(reply(status, `{"message":"`+tok+`"}`), nil)).Verify(ctx, c, "")
		if code(err) != want {
			t.Errorf("HTTP %d 應 %d:%v", status, want, err)
		}
		noSecret(t, "錯誤", err, tok)
	}
	if _, err := v(respond(reply(200, `{"nope":1}`), nil)).Verify(ctx, c, ""); code(err) != 502 {
		t.Errorf("回應格式不對:%v", err)
	}
	// 連線錯誤:Fetch 換成固定句子,不含網址 query 與 token
	_, err = v(respond(nil, errors.New("Get \"https://api.github.com/user?access_token="+tok+"\": boom "+tok))).Verify(ctx, c, "")
	if err == nil {
		t.Fatal("要失敗")
	}
	noSecret(t, "連線錯誤", err, tok)
}

func TestGitLabVerifierAndBaseURL(t *testing.T) {
	e := newSecEnv(t)
	var seen []*http.Request
	body := `{"name":"ci","user_id":42,"scopes":["read_api"],"active":true,"revoked":false}`
	e.cred.Verifiers = nil // 真的 gitlab 驗證,只把對外連線換成假的
	e.cred.Doer = doerFunc(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r)
		return reply(200, body), nil
	})
	// 預設網址
	v, err := e.set(e.boss, "o1", "gitlab", "glpat-0123456789abcdef")
	if err != nil || v.Account != `user #42 (token "ci")` || len(v.Scopes) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if got := seen[0].URL.String(); got != "https://gitlab.com/api/v4/personal_access_tokens/self" || seen[0].Header.Get("PRIVATE-TOKEN") != "glpat-0123456789abcdef" {
		t.Fatalf("%s %v", got, seen[0].Header)
	}
	// 組織設定的自建網址
	base := "https://gl.example.com"
	if _, err := e.svc.SaveGitLabSettings(e.boss, "o1", integrations.GitLabSettingsInput{BaseURL: &base}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.set(e.boss, "o1", "gitlab", "glpat-0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if got := seen[1].URL.String(); got != "https://gl.example.com/api/v4/personal_access_tokens/self" {
		t.Fatal(got)
	}
	// 已撤銷或停用:被拒
	for _, b := range []string{`{"user_id":1,"revoked":true}`, `{"user_id":1,"active":false}`} {
		body = b
		if _, err := e.set(e.boss, "o1", "gitlab", "glpat-0123456789abcdef"); code(err) != 400 {
			t.Errorf("%s 應被拒:%v", b, err)
		}
	}
}

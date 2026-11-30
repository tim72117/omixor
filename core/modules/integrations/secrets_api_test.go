package integrations_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"omixor-core/client"
	"omixor-core/service"
)

// 憑證 API(經過真的 core/api 路由):權限、write-only、body 上限、錯誤與回應都不含 token。
// 測試中對外連線一律被拒(NewClient 在 go test 裡拒絕),所以設定成功的情況在 secrets_test.go 用假驗證測

const credBase = "/api/orgs/o1/integrations/credentials"

// raw 用 c 的 token 送請求,回狀態碼與完整回應文字
func raw(t *testing.T, e *env, c *client.Client, method, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if c != nil {
		req.Header.Set("Authorization", "Bearer "+c.Token())
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func credEnv(t *testing.T, withKey bool) (*env, *client.Client, *client.Client) {
	e := newEnv(t, func(s *service.Service) {
		if withKey {
			s.Secrets = mustBox(t, key(1))
		}
	})
	boss := e.login("evo-boss")
	if _, err := boss.CreateOrg("o1", "組織一"); err != nil {
		t.Fatal(err)
	}
	if _, err := boss.SaveMember("o1", "alice@example.com", "member"); err != nil {
		t.Fatal(err)
	}
	return e, boss, e.login("evo-alice")
}

func TestCredentialAPIPermissions(t *testing.T) {
	e, boss, alice := credEnv(t, true)
	body := `{"method":"pat","token":"` + tok + `"}`
	if code, _ := raw(t, e, nil, "GET", credBase, ""); code != 401 {
		t.Errorf("未登入:%d", code)
	}
	if code, out := raw(t, e, alice, "GET", credBase, ""); code != 200 || strings.Count(out, `"configured":false`) != 6 { // 三種平台 + 三種 OAuth 應用程式
		t.Errorf("成員讀狀態:%d %s", code, out)
	}
	for _, p := range []string{"/github", "/github/delete", "/github/test"} {
		code, out := raw(t, e, alice, "POST", credBase+p, body)
		if code != 403 || strings.Contains(out, tok) {
			t.Errorf("成員 POST %s:%d %s", p, code, out)
		}
	}
	if code, _ := raw(t, e, alice, "GET", "/api/orgs/nope/integrations/credentials", ""); code != 403 && code != 404 {
		t.Errorf("不是成員的組織:%d", code)
	}
	// 管理員:測試環境不能連外 → 驗證失敗 502,不存、回應不含 token
	code, out := raw(t, e, boss, "POST", credBase+"/github", body)
	if code != 502 || strings.Contains(out, tok) {
		t.Errorf("管理員設定(連不到平台):%d %s", code, out)
	}
	if _, err := e.st.GetOrgSecret("o1", "github"); err == nil {
		t.Error("驗證失敗不該存")
	}
	if code, _ := raw(t, e, boss, "POST", credBase+"/slack", body); code != 400 {
		t.Errorf("未知 kind:%d", code)
	}
	// 沒有 GET 單筆:token 沒有任何讀回的路徑
	for _, p := range []string{"/github", "/github/token", "/github/reveal"} {
		if code, _ := raw(t, e, boss, "GET", credBase+p, ""); code != 404 && code != 405 {
			t.Errorf("GET %s 不該存在:%d", p, code)
		}
	}
}

func TestCredentialAPIBodyHandling(t *testing.T) {
	e, boss, _ := credEnv(t, true)
	huge := `{"token":"` + strings.Repeat("a", 40<<10) + `"}`
	if code, out := raw(t, e, boss, "POST", credBase+"/github", huge); code != 413 || strings.Contains(out, "aaaa") {
		t.Errorf("太大:%d", code)
	}
	for _, bad := range []string{"", "not json " + tok, `{"token":` + tok + `}`, `{"token":123}`, `[1]`} {
		code, out := raw(t, e, boss, "POST", credBase+"/github", bad)
		if code != 400 || strings.Contains(out, tok) {
			t.Errorf("格式不對 %q:%d %s", bad, code, out)
		}
	}
}

func TestCredentialAPINoKey(t *testing.T) {
	e, boss, alice := credEnv(t, false)
	code, out := raw(t, e, boss, "POST", credBase+"/github", `{"token":"`+tok+`"}`)
	if code != 503 || !strings.Contains(out, "OMIXOR_SECRET_KEY") || strings.Contains(out, tok) {
		t.Errorf("沒有金鑰:%d %s", code, out)
	}
	if code, _ := raw(t, e, alice, "GET", credBase, ""); code != 200 {
		t.Errorf("沒有金鑰仍可讀狀態:%d", code)
	}
}

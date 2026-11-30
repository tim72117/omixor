package facebook_test

import (
	"fmt"
	"strings"
	"testing"

	"omixor-core/client"
)

func credStatus(t *testing.T, e *env, boss *client.Client) map[string]any {
	t.Helper()
	code, out := e.as(boss, "GET", "/api/orgs/o1/integrations/credentials", "")
	e.want(200, code, out, "憑證列表")
	for _, c := range list(t, mustResult(t, out)) {
		if m := c.(map[string]any); m["kind"] == "facebook" {
			return m
		}
	}
	t.Fatal("列表沒有 facebook 種類")
	return nil
}

func mustResult(t *testing.T, out string) any {
	t.Helper()
	var m struct{ Result any }
	if err := jsonUnmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	return m.Result
}

func TestCredentialSaveAndVerify(t *testing.T) {
	e, boss, alice := newEnv(t)

	// 成員不能設
	code, out := e.as(alice, "POST", credP, `{"method":"page_tokens","serviceAccountJson":`+mustJSON(pagesJSON)+`}`)
	e.want(403, code, out, "成員設憑證")

	// 管理員:把 JSON 包成字串、或直接給物件、或放 token 欄位,都收
	code, out = e.as(boss, "POST", credP, `{"method":"page_tokens","serviceAccountJson":`+pagesJSON+`}`)
	e.want(200, code, out, "物件")
	st := result(t, out)
	if st["account"] != "2 pages" || st["hint"] != "2 pages" || st["configured"] != true || st["method"] != "page_tokens" {
		t.Fatalf("狀態:%v", st)
	}
	code, out = e.as(boss, "POST", credP, `{"token":`+mustJSON(pagesJSON)+`}`)
	e.want(200, code, out, "token 欄位(預設 method)")

	// Graph 收到的:每個專頁一次 GET /v24.0/<id>?fields=id,name,權杖在 Authorization 標頭、不在網址
	n := 0
	for _, r := range e.fg.find("GET", "") {
		n++
		if r.Query.Get("fields") != "id,name" || !strings.HasPrefix(r.Path, "/v24.0/") || r.Query.Get("access_token") != "" {
			t.Fatalf("驗證請求:%+v", r)
		}
		if !(r.Auth == "Bearer "+tokA && strings.HasSuffix(r.Path, pageA)) && !(r.Auth == "Bearer "+tokB && strings.HasSuffix(r.Path, pageB)) {
			t.Fatalf("權杖與專頁對不上:%+v", r)
		}
		for _, s := range secrets {
			if strings.Contains(r.Path+"?"+r.Query.Encode(), s) {
				t.Fatal("權杖出現在網址")
			}
		}
	}
	if n != 4 {
		t.Fatalf("兩次存、各兩個專頁,要 4 次驗證請求,實際 %d", n)
	}

	// 列表:只有狀態,沒有權杖
	cs := credStatus(t, e, boss)
	if cs["configured"] != true || cs["account"] != "2 pages" {
		t.Fatalf("%v", cs)
	}
	// 重新驗證
	code, out = e.as(boss, "POST", credP+"/test", ``)
	e.want(200, code, out, "重新驗證")
}

func TestCredentialRejectsBadShape(t *testing.T) {
	e, boss, _ := newEnv(t)
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf(`{"id":"%d","token":"%s"}`, 1000+i, tokA)
	}
	bad := map[string]string{
		"不是 JSON":    `not json at all ` + tokA,
		"沒有 pages":   `{}`,
		"空清單":        `{"pages":[]}`,
		"不認得的欄位":     `{"pages":[{"id":"123","token":"` + tokA + `","extra":1}]}`,
		"id 不是數字":    `{"pages":[{"id":"abc","token":"` + tokA + `"}]}`,
		"重複 id":      `{"pages":[{"id":"123","token":"` + tokA + `"},{"id":"123","token":"` + tokB + `"}]}`,
		"權杖空白":       `{"pages":[{"id":"123","token":""}]}`,
		"權杖含空白":      `{"pages":[{"id":"123","token":"has space` + tokA + `"}]}`,
		"超過 50 個專頁":  `{"pages":[` + strings.Join(many, ",") + `]}`,
		"後面多一份 JSON": `{"pages":[{"id":"123","token":"` + tokA + `"}]} {"x":1}`,
		"超過 16 KiB":  `{"pages":[{"id":"123","token":"` + tokA + `"}],"pad":"` + strings.Repeat("x", 17<<10) + `"}`,
	}
	for name, secret := range bad {
		code, out := e.as(boss, "POST", credP, `{"method":"page_tokens","serviceAccountJson":`+mustJSON(secret)+`}`)
		if code != 400 && code != 413 {
			t.Fatalf("%s:要 400,實際 %d %s", name, code, out)
		}
		noSecrets(t, name, out)
		if strings.Contains(out, "has space") || strings.Contains(out, "not json") {
			t.Fatalf("%s:錯誤訊息回顯了輸入:%s", name, out)
		}
	}
	// token 與 serviceAccountJson 同時給
	code, out := e.as(boss, "POST", credP, `{"token":"x","serviceAccountJson":`+mustJSON(pagesJSON)+`}`)
	e.want(400, code, out, "兩個欄位")
	if e.fg.hits() != 0 {
		t.Fatal("格式不對不該連 Graph")
	}
	if credStatus(t, e, boss)["configured"] == true {
		t.Fatal("格式不對不該存")
	}
}

func TestCredentialRejectedPageNotSaved(t *testing.T) {
	e, boss, _ := newEnv(t)
	// 第二個專頁的權杖是錯的 → 整份不存
	body := fmt.Sprintf(`{"pages":[{"id":%q,"token":%q},{"id":%q,"token":"EAAB_WrongTokenWrongToken0123456789"}]}`, pageA, tokA, pageB)
	code, out := e.as(boss, "POST", credP, `{"method":"page_tokens","serviceAccountJson":`+mustJSON(body)+`}`)
	e.want(400, code, out, "權杖被拒")
	if !strings.Contains(out, "rejected the credential") || !strings.Contains(out, "nothing was saved") || strings.Contains(out, "WrongToken") {
		t.Fatalf("訊息:%s", out)
	}
	if credStatus(t, e, boss)["configured"] == true {
		t.Fatal("被拒的憑證不該存")
	}
	// 上游壞掉也不存(Graph 的說明本來就給人看,但權杖一定被遮掉)
	e.fg.set(500, nil, `{"error":{"message":"SECRETDETAIL `+tokA+`","code":2}}`)
	code, out = e.as(boss, "POST", credP, `{"method":"page_tokens","serviceAccountJson":`+mustJSON(pagesJSON)+`}`)
	if code == 200 {
		t.Fatalf("上游壞掉:%d %s", code, out)
	}
	noSecrets(t, "上游壞掉", out)
	if credStatus(t, e, boss)["configured"] == true {
		t.Fatal("驗證失敗不該存")
	}
}

func TestCredentialUsesConfiguredVersion(t *testing.T) {
	e, boss, _ := newEnv(t)
	code, out := e.as(boss, "POST", o1+"settings", `{"apiVersion":"v25.0"}`)
	e.want(200, code, out, "設版本")
	e.setup(boss)
	for _, r := range e.fg.all() {
		if !strings.HasPrefix(r.Path, "/v25.0/") {
			t.Fatalf("要用設定的版本:%s", r.Path)
		}
	}
}

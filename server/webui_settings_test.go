package server

import (
	"strings"
	"testing"
)

// 設定:組織成員與組織層的功能開關開給瀏覽器 cookie(權限在核心:成員讀、組織管理員寫);
// 組織的刪除維持關閉;系統層的功能開關只給伺服器管理員(webui_admin_test.go)

const membersBase = "/api/orgs/o/members"

func memberRoles(t *testing.T, x *agentFixture, cookie string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range x.ok(cookie, "GET", membersBase, "")["result"].([]any) {
		m := m.(map[string]any)
		out[m["email"].(string)] = m["role"].(string)
	}
	return out
}

func TestWebMembers(t *testing.T) {
	x := newAgentFixture(t)
	// 讀:成員讀得到整份;別組織 403;沒登入 401
	if got := memberRoles(t, x, x.amy); got["boss@x"] != "admin" || got["amy@x"] != "member" || len(got) != 2 {
		t.Fatalf("成員清單:%v", got)
	}
	wantCode(t, browser(x.o, x.zed, "GET", membersBase, ""), 403, "別組織讀成員")
	wantCode(t, x.o.do("GET", membersBase, ""), 401, "沒登入")

	// 寫:成員(含想幫自己升級)與別組織的成員 403,不是網頁版的限制
	x.denied("POST", membersBase, `{"email":"zed@x","role":"member"}`, "新增成員")
	x.denied("POST", membersBase, `{"email":"amy@x","role":"admin"}`, "自己升級")
	x.denied("POST", membersBase+"/remove", `{"email":"boss@x"}`, "移除成員")
	if got := memberRoles(t, x, x.boss); got["amy@x"] != "member" || len(got) != 2 {
		t.Fatalf("被拒絕的請求不能改到成員:%v", got)
	}
	// 組織管理員:加入已存在的伺服器使用者、改角色、移除;壞輸入 400
	x.ok(x.boss, "POST", membersBase, `{"email":"zed@x","role":"member"}`)
	x.ok(x.boss, "POST", membersBase, `{"email":"amy@x","role":"admin"}`)
	if got := memberRoles(t, x, x.amy); got["zed@x"] != "member" || got["amy@x"] != "admin" {
		t.Fatalf("新增與改角色:%v", got)
	}
	wantCode(t, browser(x.o, x.boss, "POST", membersBase, `{"email":"zed@x","role":"owner"}`), 400, "壞角色")
	wantCode(t, browser(x.o, x.boss, "POST", membersBase, `{"email":"nope"}`), 400, "壞 email")
	// 還不是伺服器使用者的 email:要伺服器管理員才能建,瀏覽器裡當一般成員,所以 403 並說明
	w := browser(x.o, x.boss, "POST", membersBase, `{"email":"new@x","role":"member"}`)
	wantCode(t, w, 403, "新使用者")
	if !strings.Contains(w.Body.String(), "伺服器管理員") || strings.Contains(w.Body.String(), "網頁版的登入") {
		t.Fatalf("要說明由核心:%s", w.Body.String())
	}
	x.ok(x.boss, "POST", membersBase+"/remove", `{"email":"zed@x"}`)
	if got := memberRoles(t, x, x.boss); len(got) != 2 {
		t.Fatalf("移除後:%v", got)
	}
	wantCode(t, browser(x.o, x.boss, "POST", membersBase+"/remove", `{"email":"zed@x"}`), 404, "重複移除")
	// CSRF
	c := tSessionCookie + "=" + x.boss
	wantCode(t, x.o.do("POST", membersBase, `{"email":"zed@x"}`, "Cookie", c), 403, "缺 CSRF")
	wantCode(t, x.o.do("POST", membersBase+"/remove", `{"email":"amy@x"}`, "Cookie", c, "X-Omixor-CSRF", "1", "Origin", "https://evil.test"), 403, "別的來源")
	if got := memberRoles(t, x, x.boss); len(got) != 2 {
		t.Fatalf("被擋的請求不能動成員:%v", got)
	}
}

func TestWebOrgFeatures(t *testing.T) {
	x := newAgentFixture(t)
	read := func(cookie string) map[string]any {
		return x.ok(cookie, "GET", "/api/orgs/o/system", "")["result"].(map[string]any)
	}
	if read(x.amy)["canEdit"] != false || read(x.boss)["canEdit"] != true {
		t.Fatal("canEdit 要照組織角色")
	}
	wantCode(t, browser(x.o, x.zed, "GET", "/api/orgs/o/system", ""), 403, "別組織讀")
	// 找一個可以開關的功能
	var key string
	var on bool
	for _, f := range read(x.boss)["features"].([]any) {
		f := f.(map[string]any)
		if f["required"] != true && f["system"] != false && !strings.Contains(f["key"].(string), ".") {
			key, on = f["key"].(string), f["on"] == true
			break
		}
	}
	if key == "" {
		t.Fatal("找不到可以開關的功能")
	}
	body := func(v bool) string {
		return `{"features":{"` + key + `":` + map[bool]string{true: "true", false: "false"}[!v] + `}}`
	}
	x.denied("POST", "/api/orgs/o/system", body(on), "改功能開關")
	r := x.ok(x.boss, "POST", "/api/orgs/o/system", body(on))["result"].(map[string]any)
	if r["saved"] != true {
		t.Fatalf("儲存:%v", r)
	}
	for _, f := range read(x.amy)["features"].([]any) {
		if f := f.(map[string]any); f["key"] == key && (f["on"] == on || f["changed"] != true) {
			t.Fatalf("開關要改變:%v", f)
		}
	}
	x.ok(x.boss, "POST", "/api/orgs/o/system", `{"reset":["`+key+`"]}`)
	wantCode(t, browser(x.o, x.boss, "POST", "/api/orgs/o/system", `{}`), 400, "沒有要改的")
	wantCode(t, browser(x.o, x.boss, "POST", "/api/orgs/o/system", `{"features":{"nope.nothing":true}}`), 400, "沒登記的功能")
	wantCode(t, x.o.do("POST", "/api/orgs/o/system", body(on), "Cookie", tSessionCookie+"="+x.boss), 403, "缺 CSRF")
}

// 組織的刪除:組織管理員(同時是伺服器管理員)與成員的瀏覽器都 403(網頁版的限制)。建立與改外觀見 webui_orgs_test.go
func TestWebOrgDeleteClosed(t *testing.T) {
	x := newAgentFixture(t)
	for name, c := range map[string]string{"組織管理員": x.boss, "成員": x.amy} {
		w := browser(x.o, c, "POST", "/api/orgs/o/delete", "")
		wantCode(t, w, 403, name+" 刪除組織")
		if !strings.Contains(w.Body.String(), "網頁版的登入不能做這個操作") {
			t.Fatalf("要是網頁版的限制:%s", w.Body.String())
		}
	}
	// o 還在
	if got := memberRoles(t, x, x.amy); len(got) != 2 {
		t.Fatalf("組織不能被動到:%v", got)
	}
}

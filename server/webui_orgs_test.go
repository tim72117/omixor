package server

import (
	"encoding/json"
	"testing"

	"omixor-core/model"
)

// 瀏覽器的組織操作:外觀(PUT)給該組織的管理員,建立(POST)只給伺服器管理員且是唯一不降級的路由,刪除一律關閉
func TestWebUIOrgEditAndCreate(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x") // 伺服器管理員,也是 o 的管理員
	amy := webSessionFor(t, o, f, "ev-2", "amy@x")   // o 的成員
	zed := webSessionFor(t, o, f, "ev-3", "zed@x")   // o2 的管理員,不是伺服器管理員
	edit := `{"name":"新名稱","symbol":"star","color":"teal","note":"備註"}`

	// 改外觀:組織管理員 OK;成員、別組織的管理員 403
	wantCode(t, browser(o, amy, "PUT", "/api/orgs/o", edit), 403, "成員改外觀")
	wantCode(t, browser(o, zed, "PUT", "/api/orgs/o", edit), 403, "別組織的管理員改外觀")
	wantCode(t, browser(o, boss, "PUT", "/api/orgs/o", edit), 200, "組織管理員改外觀")
	if g, _ := o.svc.Store.GetOrg("o"); g.Name != "新名稱" || g.Symbol != "star" || g.Note != "備註" {
		t.Fatal(g)
	}
	// 伺服器管理員在瀏覽器當一般成員:不是成員的組織(o2)不能改
	wantCode(t, browser(o, boss, "PUT", "/api/orgs/o2", edit), 403, "伺服器管理員改不是成員的組織")
	// 結構欄位與 id 不能改
	wantCode(t, browser(o, boss, "PUT", "/api/orgs/o", `{"name":"x","createdAt":"2001-01-01T00:00:00Z"}`), 400, "改建立時間")
	wantCode(t, browser(o, boss, "PUT", "/api/orgs/o", `{"id":"o2","name":"x"}`), 400, "body 的 id 對不上路徑")
	// CSRF
	c := tSessionCookie + "=" + boss
	wantCode(t, o.do("PUT", "/api/orgs/o", edit, "Cookie", c), 403, "缺 CSRF 標頭")
	wantCode(t, o.do("PUT", "/api/orgs/o", edit, "Cookie", c, "X-Omixor-CSRF", "1", "Origin", "https://evil.test"), 403, "別的來源")

	// 建立:伺服器管理員 OK;建立者成為管理員成員(降級後看得到、管得了);非伺服器管理員 403
	wantCode(t, browser(o, amy, "POST", "/api/orgs", `{"id":"n1","name":"成員建的"}`), 403, "成員建立")
	wantCode(t, browser(o, zed, "POST", "/api/orgs", `{"id":"n2","name":"組織管理員建的"}`), 403, "別組織的管理員建立")
	wantCode(t, o.do("POST", "/api/orgs", `{"id":"n3","name":"x"}`, "Cookie", c), 403, "缺 CSRF 標頭")
	wantCode(t, o.do("POST", "/api/orgs", `{"id":"n3","name":"x"}`, "Cookie", c, "X-Omixor-CSRF", "1", "Origin", "https://evil.test"), 403, "別的來源")
	for _, id := range []string{"n1", "n2", "n3"} {
		if _, err := o.svc.Store.GetOrg(id); err == nil {
			t.Fatalf("被拒的請求不能建出組織 %s", id)
		}
	}
	w := browser(o, boss, "POST", "/api/orgs", `{"id":"made","name":"新組織","symbol":"star","color":"teal"}`)
	wantCode(t, w, 200, "伺服器管理員建立")
	if r, err := o.svc.Store.MemberRole("made", "u1"); err != nil || r != "admin" {
		t.Fatal("建立者要成為管理員成員", r, err)
	}
	var list struct{ Result []model.Org }
	if err := json.Unmarshal(browser(o, boss, "GET", "/api/orgs", "").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, g := range list.Result {
		seen[g.ID] = g.MyRole
	}
	if seen["made"] != "admin" || len(seen) != 2 {
		t.Fatalf("降級後只看得到自己是成員的組織:%v", seen)
	}
	wantCode(t, browser(o, boss, "PUT", "/api/orgs/made", `{"name":"建好就能改"}`), 200, "建立後能改外觀")
	wantCode(t, browser(o, boss, "POST", "/api/orgs", `{"id":"made","name":"重複"}`), 409, "重複的 id")
	wantCode(t, browser(o, boss, "POST", "/api/orgs", `{"id":"bad id!","name":"x"}`), 400, "id 格式")

	// 建立組織不降級;不在 serverAdminPatterns 的伺服器管理員專屬路由照舊 403(就算同一個 cookie)
	for _, r := range [][3]string{{"GET", "/api/admin/tokens", ""}, {"GET", "/api/orgs/o2/members", ""}, {"POST", "/api/orgs/o2/members", `{"email":"amy@x"}`}, {"PUT", "/api/orgs/o2", edit}} {
		if w := browser(o, boss, r[0], r[1], r[2]); w.Code != 403 {
			t.Fatalf("%s %s 仍要降級:%d %s", r[0], r[1], w.Code, w.Body.String())
		}
	}

	// 刪除一律不開(含剛建的、自己是管理員的組織);CLI 的 omx_ token 照舊
	for _, id := range []string{"o", "made", "o2"} {
		wantCode(t, browser(o, boss, "POST", "/api/orgs/"+id+"/delete", ""), 403, "瀏覽器刪除 "+id)
		if _, err := o.svc.Store.GetOrg(id); err != nil {
			t.Fatalf("組織 %s 不能被刪:%v", id, err)
		}
	}
	wantCode(t, o.do("POST", "/api/orgs/made/delete", "", "Authorization", "Bearer omx_mac"), 200, "omx_ token 可以刪")
}

// 建立組織每個使用者每分鐘有上限(獨立於憑證的名額);別人與 omx_ token 不受影響
func TestWebUIOrgCreateThrottled(t *testing.T) {
	o, f := newWebUI(t)
	boss := webSessionFor(t, o, f, "ev-1", "boss@x")
	for i := 0; i < throttlePerUser; i++ {
		id := "t" + string(rune('a'+i))
		if w := browser(o, boss, "POST", "/api/orgs", `{"id":"`+id+`","name":"x"}`); w.Code != 200 {
			t.Fatalf("第 %d 次:%d %s", i+1, w.Code, w.Body.String())
		}
	}
	w := browser(o, boss, "POST", "/api/orgs", `{"id":"over","name":"x"}`)
	wantCode(t, w, 429, "超過上限")
	if _, err := o.svc.Store.GetOrg("over"); err == nil {
		t.Fatal("被限頻的請求不能建出組織")
	}
	wantCode(t, browser(o, boss, "GET", "/api/orgs", ""), 200, "讀取不限頻")
	// 不佔憑證的名額:憑證路由(沒設金鑰也不是 429)
	if w := browser(o, boss, "POST", credBase+"/github/test", ""); w.Code == 429 {
		t.Fatal("建立組織不該用掉憑證的名額")
	}
	if w := o.do("POST", "/api/orgs", `{"id":"cli1","name":"x"}`, "Authorization", "Bearer omx_mac"); w.Code != 200 {
		t.Fatalf("omx_ token 不受限頻:%d %s", w.Code, w.Body.String())
	}
}

// status 的 serverAdmin 只給畫面決定要不要顯示「新增組織」;user.admin 仍是 false
func TestWebUIStatusServerAdminFlag(t *testing.T) {
	o, f := newWebUI(t)
	for email, want := range map[string]bool{"boss@x": true, "amy@x": false, "zed@x": false} {
		tok := webSessionFor(t, o, f, "ev-"+email, email)
		u := jsonBody(t, browser(o, tok, "GET", "/api/auth/web/status", ""))["user"].(map[string]any)
		if u["serverAdmin"] != want || u["admin"] != false {
			t.Fatalf("%s:%v", email, u)
		}
	}
}

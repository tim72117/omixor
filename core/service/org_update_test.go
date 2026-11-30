package service_test

import (
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/storetest"
)

// 組織外觀(名稱、圖示、顏色、備註)的修改權限:組織管理員、伺服器管理員可以;成員、別的組織的管理員、角色不行;結構欄位組織管理員改不了
func TestUpdateOrgAuthz(t *testing.T) {
	e := newAuthzEnv(t)
	srv := &model.Principal{User: model.User{ID: "root", Email: "root@x", Role: "admin"}}
	edit := model.Org{ID: "o1", Name: " 新名稱 ", Symbol: "star", Color: "teal", Note: "備註"}

	for name, c := range map[string]struct {
		p    *model.Principal
		code int
	}{"成員": {e.alice, 403}, "別組織管理員": {e.zed, 403}, "別組織成員": {e.eve, 403}, "角色": {e.agent, 403}} {
		if err := e.svc.UpdateOrg(c.p, edit); service.Code(err) != c.code {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if o, _ := e.svc.Store.GetOrg("o1"); o.Name != "組織一" {
		t.Fatal("被拒的請求不能改到資料", o)
	}

	if err := e.svc.UpdateOrg(e.boss, edit); err != nil {
		t.Fatal(err)
	}
	o, _ := e.svc.Store.GetOrg("o1")
	if o.Name != "新名稱" || o.Symbol != "star" || o.Color != "teal" || o.Note != "備註" {
		t.Fatal(o)
	}

	// 結構欄位:建立時間不同 → 400;沒帶或相同(原樣送回)→ 可以;MyRole 不會寫入
	bad := edit
	bad.CreatedAt = model.Time{Time: o.CreatedAt.Add(-48 * time.Hour)}
	if err := e.svc.UpdateOrg(e.boss, bad); service.Code(err) != 400 {
		t.Fatal("組織管理員不能改建立時間", err)
	}
	same := edit
	same.CreatedAt, same.MyRole = o.CreatedAt, "member"
	if err := e.svc.UpdateOrg(e.boss, same); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.UpdateOrg(e.boss, model.Org{ID: "o1", Name: " "}); service.Code(err) != 400 {
		t.Fatal("空名稱", err)
	}

	// 伺服器管理員:所有組織;不存在的組織 404
	if err := e.svc.UpdateOrg(srv, model.Org{ID: "o2", Name: "由伺服器管理員改"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.UpdateOrg(srv, model.Org{ID: "nope", Name: "x"}); service.Code(err) != 404 {
		t.Fatal(err)
	}
}

// 瀏覽器建立組織:建立者成為管理員成員(瀏覽器裡伺服器管理員當一般成員,不加就看不到);非瀏覽器(CLI)不加,維持原本行為
func TestCreateOrgBrowserAddsCreatorAsAdmin(t *testing.T) {
	st := storetest.New(t)
	svc := &service.Service{Store: st}
	_ = st.SaveUser(model.User{ID: "root", Email: "root@x", Role: "admin", CreatedAt: model.Now()})
	cli := &model.Principal{User: model.User{ID: "root", Email: "root@x", Role: "admin"}}
	if _, err := svc.CreateOrgWith(cli, model.Org{ID: "c1", Name: "CLI"}); err != nil {
		t.Fatal(err)
	}
	if r, err := st.MemberRole("c1", "root"); err == nil {
		t.Fatal("CLI 建立不該加成員", r)
	}
	web := *cli
	web.Browser = true
	if _, err := svc.CreateOrgWith(&web, model.Org{ID: "w1", Name: "Web"}); err != nil {
		t.Fatal(err)
	}
	if r, err := st.MemberRole("w1", "root"); err != nil || r != "admin" {
		t.Fatal(r, err)
	}
	// 當一般成員(降級後)能在清單裡看到自己建的組織
	member := web
	member.User.Role = "member"
	if l, err := svc.ListOrgs(&member); err != nil || len(l) != 1 || l[0].ID != "w1" || l[0].MyRole != "admin" {
		t.Fatal(l, err)
	}
	if _, err := svc.CreateOrgWith(&model.Principal{User: model.User{ID: "u9", Role: "member"}, Browser: true}, model.Org{ID: "x1", Name: "x"}); service.Code(err) != 403 {
		t.Fatal("非伺服器管理員 403", err)
	}
}

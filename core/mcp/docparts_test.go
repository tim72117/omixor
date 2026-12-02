package mcp_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/store"
	"omixor-core/storetest"
)

// docs 分段讀、doc_save 局部修改
func TestDocPartsTools(t *testing.T) {
	st := storetest.New(t)
	svc := &service.Service{Store: st}
	now := model.Now()
	_ = st.SaveUser(model.User{ID: "u1", Email: "boss@x", Role: "member", CreatedAt: now})
	_ = st.CreateOrg(model.Org{ID: "lab", Name: "實驗室", CreatedAt: now})
	_ = st.SaveMember(model.Member{Org: "lab", UserID: "u1", Email: "boss@x", Role: "admin", AddedAt: now})
	boss := &model.Principal{User: model.User{ID: "u1", Email: "boss@x", Role: "member"}}
	admin := mcp.AdminEndpoint(mcp.AdminEndpointConfig{
		Resolve: func(r *http.Request) (backend.Backend, string, error) {
			return &backend.Local{Svc: svc, P: boss}, "lab", nil
		},
	})
	body := "# 構想\n\n## 定位\n\n- 一句話:動態牆\n\n## 待決定\n\n- 誰來寫\n"
	d := ok(t, admin, "", "doc_save", map[string]any{"title": "動態牆", "section": "docs", "body": body})
	id := d["id"].(string)

	full := ok(t, admin, "", "docs", map[string]any{"id": id})
	if full["body"] != body || full["version"] == "" {
		t.Fatal("短文件只給 id 回全文與版本", full)
	}
	o := ok(t, admin, "", "docs", map[string]any{"id": id, "outline": true})
	if len(o["outline"].([]any)) != 3 || o["body"] != nil || o["text"] != nil {
		t.Fatal("只回大綱", o)
	}
	p := ok(t, admin, "", "docs", map[string]any{"id": id, "part": "待決定"})
	if p["text"] != "## 待決定\n\n- 誰來寫\n" || p["partial"] != true {
		t.Fatalf("讀一段:%q", p["text"])
	}
	gr := ok(t, admin, "", "docs", map[string]any{"id": id, "grep": "動態"})
	if m := gr["matches"].([]any); len(m) != 1 || m[0].(map[string]any)["line"].(float64) != 5 {
		t.Fatal("搜尋", gr)
	}

	ver := o["version"].(string)
	r := ok(t, admin, "", "doc_save", map[string]any{"id": id, "base_version": ver, "edits": []any{map[string]any{"old": "誰來寫", "new": "誰來寫?研發基地"}}})
	if r["from"].(float64) != 9 || !strings.Contains(r["text"].(string), "研發基地") || r["version"] == ver || r["body"] != nil {
		t.Fatal("局部修改只回改到的行", r)
	}
	ok(t, admin, "", "doc_save", map[string]any{"id": id, "append_to_part": "定位", "content": "- 對象:學員"})
	fails(t, admin, "", "doc_save", map[string]any{"id": id, "base_version": ver, "replace_part": "定位", "content": "x"},
		id+" 已經被改過(目前版本 "+mustVersion(t, svc, boss, id)+",你讀到的是 "+ver+"):請重讀大綱與那一段再改")
	fails(t, admin, "", "doc_save", map[string]any{"id": id, "edits": []any{map[string]any{"old": "x", "new": "y"}}, "body": "z"},
		"Partial edits (edits, replace_part, append_to_part) cannot be combined with body; save in two steps")
	got, _ := svc.GetDoc(boss, "lab", id)
	if !strings.Contains(got.Body, "- 一句話:動態牆\n\n- 對象:學員\n\n## 待決定") {
		t.Fatalf("%q", got.Body)
	}

	// 長文件只給 id:只回大綱與開頭
	long := "# 長文件\n\n" + strings.Repeat("一二三四五六七八九十\n", 700)
	ld := ok(t, admin, "", "doc_save", map[string]any{"title": "長", "section": "docs", "body": long})
	lv := ok(t, admin, "", "docs", map[string]any{"id": ld["id"]})
	if lv["body"] != nil || lv["outline"] == nil || lv["note"] == nil {
		t.Fatal("長文件不回全文", lv["note"])
	}
	if lf := ok(t, admin, "", "docs", map[string]any{"id": ld["id"], "full": true}); lf["body"] != long {
		t.Fatal("full 一定回全文")
	}
}

func mustVersion(t *testing.T, svc *service.Service, p *model.Principal, id string) string {
	t.Helper()
	d, err := svc.GetDoc(p, "lab", id)
	if err != nil {
		t.Fatal(err)
	}
	return model.DocVersion(d.Body)
}

// TestDocSaveReturnsVersion 每一條存檔路徑都要回 version,且等於之後 docs 讀到的版本,
// 並且能直接拿來當下一次局部修改的 base_version(不必重讀)
func TestDocSaveReturnsVersion(t *testing.T) {
	st := storetest.New(t)
	svc := &service.Service{Store: st}
	now := model.Now()
	_ = st.SaveUser(model.User{ID: "u1", Email: "boss@x", Role: "member", CreatedAt: now})
	_ = st.CreateOrg(model.Org{ID: "lab", Name: "實驗室", CreatedAt: now})
	_ = st.SaveMember(model.Member{Org: "lab", UserID: "u1", Email: "boss@x", Role: "admin", AddedAt: now})
	boss := &model.Principal{User: model.User{ID: "u1", Email: "boss@x", Role: "member"}}
	admin := mcp.AdminEndpoint(mcp.AdminEndpointConfig{
		Resolve: func(r *http.Request) (backend.Backend, string, error) {
			return &backend.Local{Svc: svc, P: boss}, "lab", nil
		},
	})
	// 驗證回傳的 version 與 docs 讀到的一致
	same := func(step string, r map[string]any, id string) {
		t.Helper()
		v, _ := r["version"].(string)
		if v == "" {
			t.Fatalf("%s:回傳沒有 version:%v", step, r)
		}
		if got := ok(t, admin, "", "docs", map[string]any{"id": id})["version"]; got != v {
			t.Fatalf("%s:version %v 與 docs 讀到的 %v 不一致", step, v, got)
		}
	}
	r := ok(t, admin, "", "doc_save", map[string]any{"title": "版本", "section": "docs", "body": "# 甲\n\n一\n\n# 乙\n\n二\n"})
	id := r["id"].(string)
	same("create", r, id)
	same("body", ok(t, admin, "", "doc_save", map[string]any{"id": id, "body": "# 甲\n\n一\n\n# 乙\n\n二\n三\n"}), id)
	same("append_body", ok(t, admin, "", "doc_save", map[string]any{"id": id, "append_body": "四\n"}), id)
	same("title/tags", ok(t, admin, "", "doc_save", map[string]any{"id": id, "title": "新標題", "tags": []any{"a"}}), id)
	same("move", ok(t, admin, "", "doc_save", map[string]any{"id": id, "section": "overview"}), id)
	e := ok(t, admin, "", "doc_save", map[string]any{"id": id, "edits": []any{map[string]any{"old": "二", "new": "二二"}}})
	same("edits", e, id)
	// 連續局部修改:直接用上一次回傳的 version 當 base_version,不重讀
	e2 := ok(t, admin, "", "doc_save", map[string]any{"id": id, "base_version": e["version"], "edits": []any{map[string]any{"old": "二二", "new": "二二二"}}})
	same("chained edit", e2, id)
	// 完整更新的 version 也能直接當 base_version
	u := ok(t, admin, "", "doc_save", map[string]any{"id": id, "body": "# 甲\n\n新\n"})
	e3 := ok(t, admin, "", "doc_save", map[string]any{"id": id, "base_version": u["version"], "append_to_part": "甲", "content": "尾"})
	same("edit after full update", e3, id)
}

// 整份覆寫(body)帶過期的 base_version 回衝突、不寫入;版本相符或沒帶照舊覆寫
func TestDocOverwriteBaseVersion(t *testing.T) {
	u := newUni(t)
	d := callRes(t, u.old, "doc_save", map[string]any{"title": "overwrite", "section": "docs", "body": "v1"}).obj(t)
	id, v1 := d["id"].(string), d["version"].(string)
	save := func(args map[string]any) result {
		args["id"] = id
		return callRes(t, u.old, "doc_save", args)
	}
	r := save(map[string]any{"body": "v2", "base_version": v1})
	if r.isErr {
		t.Fatal(r.all())
	}
	v2 := r.obj(t)["version"].(string)
	stale := save(map[string]any{"body": "v3", "base_version": v1, "title": "stale-title"})
	if want := id + " 已經被改過(目前版本 " + v2 + ",你讀到的是 " + v1 + ")"; !stale.isErr || !strings.Contains(stale.all(), want) || !strings.Contains(stale.all(), "409") {
		t.Fatal(stale.all())
	}
	got := callRes(t, u.old, "docs", map[string]any{"id": id}).obj(t)
	if got["body"] != "v2" || got["title"] != "overwrite" {
		t.Fatal("stale overwrite must not write", got)
	}
	if r := save(map[string]any{"body": "v4"}); r.isErr {
		t.Fatal("without base_version", r.all())
	}
	if r := save(map[string]any{"append_body": "tail", "base_version": v1}); r.isErr {
		t.Fatal("append_body ignores base_version", r.all())
	}
	// store 的條件寫入(跨實例的保險):內文不是讀到的那份就不寫
	cur, err := u.svc.Store.GetDoc("lab", id)
	if err != nil {
		t.Fatal(err)
	}
	next := cur.Clone()
	next.Body = "v5"
	if err := u.svc.Store.UpdateDocIfBody("lab", next, "not-the-body"); !errors.Is(err, store.ErrVersionConflict) {
		t.Fatal("want conflict", err)
	}
	if got, _ := u.svc.Store.GetDoc("lab", id); got.Body != cur.Body {
		t.Fatalf("conflict must not write: %q", got.Body)
	}
	if err := u.svc.Store.UpdateDocIfBody("lab", next, cur.Body); err != nil {
		t.Fatal(err)
	}
	next.ID = "DOC-999999"
	if err := u.svc.Store.UpdateDocIfBody("lab", next, cur.Body); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("want not found", err)
	}
}

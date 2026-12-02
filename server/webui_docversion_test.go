package server

import (
	"encoding/json"
	"testing"

	"omixor-core/model"
	"omixor-core/service"
)

// 瀏覽器 session 讀、改文件的回應帶 version;整份覆寫帶過期的 baseVersion 回 409、不寫入
func TestWebUIDocVersion(t *testing.T) {
	o, f := newWebUI(t)
	boss, err := o.svc.Store.UserByID("u1")
	if err != nil {
		t.Fatal(err)
	}
	d, err := o.svc.CreateDoc(&model.Principal{User: *boss}, "o", service.DocInput{Title: "t", Section: "docs", Body: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	tok := webSessionFor(t, o, f, "ev-2", "amy@x")
	path := "/api/orgs/o/docs/" + d.ID
	type doc struct{ ID, Title, Body, Version string }
	get := func() doc {
		w := browser(o, tok, "GET", path, "")
		wantCode(t, w, 200, "GET")
		var r struct{ Result doc }
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		return r.Result
	}
	v1 := get()
	if v1.ID != d.ID || v1.Body != "v1" || v1.Version != model.DocVersion("v1") {
		t.Fatalf("%+v", v1)
	}
	w := browser(o, tok, "POST", path, `{"body":"v2","baseVersion":"`+v1.Version+`"}`)
	wantCode(t, w, 200, "覆寫")
	var r struct{ Result doc }
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || r.Result.Version != model.DocVersion("v2") || r.Result.Body != "v2" {
		t.Fatal(err, w.Body.String())
	}
	wantCode(t, browser(o, tok, "POST", path, `{"body":"v3","title":"x","baseVersion":"`+v1.Version+`"}`), 409, "過期版本")
	if got := get(); got.Body != "v2" || got.Title != "t" {
		t.Fatalf("衝突不能寫入:%+v", got)
	}
}

package server

import (
	"encoding/json"
	"slices"
	"testing"

	"omixor-core/module"
)

// 畫面的功能開關靠 GET /api/modules 知道編進了哪些模組:瀏覽器 session 要讀得到(以前 403,plugin 的分頁全部不見)。
// 沒有 build tag:預設與最小組合(omixor_minimal)都跑,清單就是這個執行檔編進來的模組。
func TestWebModulesListMinimalAndDefault(t *testing.T) {
	o, f := newWebUI(t)
	amy := webSessionFor(t, o, f, "e2", "amy@x")
	w := browser(o, amy, "GET", "/api/modules", "")
	wantCode(t, w, 200, "成員的瀏覽器 session 讀模組清單")
	var out struct {
		Result []module.Info `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	got, want := []string{}, []string{}
	for _, m := range out.Result {
		got = append(got, m.ID)
	}
	for _, m := range module.All() {
		want = append(want, m.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("模組清單:%v,要 %v", got, want)
	}
	if w := o.do("GET", "/api/modules", ""); w.Code != 401 {
		t.Fatalf("沒登入要 401:%d %s", w.Code, w.Body.String())
	}
}

package server

import (
	"strings"
	"testing"
)

// 圖表渲染開給瀏覽器 cookie:成員可用、別組織的成員 403、沒登入 401、POST 要 CSRF 標頭與同源;結果沒有腳本
func TestWebDiagramRender(t *testing.T) {
	x := newAgentFixture(t)
	const path = "/api/orgs/o/diagram/render"
	const body = `{"kind":"flowchart","spec":"flowchart TD\n A([開始]) --> B{<script>?}"}`
	r := x.ok(x.amy, "POST", path, body)["result"].(map[string]any)
	svg, _ := r["svg"].(string)
	if !strings.HasPrefix(svg, "<svg") || strings.Contains(strings.ToLower(svg), "<script") {
		t.Fatalf("結果:%v", r)
	}
	if r := x.ok(x.amy, "POST", path, `{"kind":"wireframe","spec":{"root":{"type":"col","children":["hi"]}}}`)["result"].(map[string]any); r["svg"] == nil {
		t.Fatalf("線框圖:%v", r)
	}
	if r := x.ok(x.amy, "POST", path, `{"kind":"nope","spec":"x"}`)["result"].(map[string]any); r["error"] == nil {
		t.Fatalf("壞種類要 error:%v", r)
	}
	wantCode(t, browser(x.o, x.zed, "POST", path, body), 403, "別組織的成員")
	wantCode(t, x.o.do("POST", path, body), 401, "沒登入")
	c := tSessionCookie + "=" + x.amy
	wantCode(t, x.o.do("POST", path, body, "Cookie", c), 403, "缺 CSRF")
	wantCode(t, x.o.do("POST", path, body, "Cookie", c, "X-Omixor-CSRF", "1", "Origin", "https://evil.test"), 403, "別的來源")
	wantCode(t, browser(x.o, x.amy, "POST", path, `{"kind":"flowchart","spec":"`+strings.Repeat("a", 300<<10)+`"}`), 413, "超大")
	w := browser(x.o, x.amy, "POST", path, body)
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cookie 回應不快取:%v", w.Header())
	}
}

package api_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

// 圖表渲染路由:成員可用(物件與字串的 spec、wireframe、flowchart、mermaid)、非成員 403、未登入 401、
// 種類或描述有錯回 {result:{error}}、超大 413、壞 JSON 400、輸出可以放進 <img data:>(沒有腳本)
func TestDiagramRender(t *testing.T) {
	e := newEnv(t)
	boss := e.login("evo-boss")
	if _, err := boss.CreateOrg("lab", "實驗室"); err != nil {
		t.Fatal(err)
	}
	if _, err := boss.SaveMember("lab", "alice@example.com", "member"); err != nil {
		t.Fatal(err)
	}
	if _, err := boss.SaveUser("bob@example.com", nil, nil); err != nil {
		t.Fatal(err)
	}
	alice := e.login("evo-alice")
	bob := e.login("evo-bob") // 不是任何組織的成員
	const path = "/api/orgs/lab/diagram/render"
	render := func(kind string, spec any) map[string]any {
		t.Helper()
		code, out := e.rawDo(alice, "POST", path, nil, map[string]any{"kind": kind, "spec": spec})
		if code != 200 {
			t.Fatalf("%s:%d %v", kind, code, out)
		}
		r, _ := out["result"].(map[string]any)
		if r == nil {
			t.Fatalf("%s 沒有 result:%v", kind, out)
		}
		return r
	}
	safe := func(r map[string]any) {
		t.Helper()
		svg, _ := r["svg"].(string)
		if !strings.HasPrefix(svg, "<svg") || r["width"].(float64) <= 0 || r["height"].(float64) <= 0 {
			t.Fatalf("不是 SVG:%v", r)
		}
		low := strings.ToLower(svg)
		for _, w := range []string{"<script", "<foreignobject", "<iframe", "xlink:", "<image", "<use", " onload=", " onclick="} {
			if strings.Contains(low, w) {
				t.Fatalf("SVG 含 %q", w)
			}
		}
	}

	wf := map[string]any{"root": map[string]any{"type": "col", "children": []any{
		map[string]any{"type": "button", "text": `<script>alert(1)</script>`}}}}
	safe(render("wireframe", wf))
	safe(render("Wireframe", `{"root": {"type": "col", "children": ["你好"]}}`)) // 字串的 spec、種類不分大小寫
	safe(render("flowchart", "flowchart TD\n  A([開始]) --> B{<script>?}\n  B -->|是| C[完成]"))
	safe(render("mermaid", "graph LR\n  A --> B"))
	safe(render("flowchart", map[string]any{"nodes": []any{map[string]any{"id": "a", "label": "A"}}, "edges": []any{}}))

	// 種類不支援、描述有錯:HTTP 200,{result:{error}}
	for _, c := range []struct {
		kind string
		spec any
	}{{"pie", "x"}, {"", "x"}, {"wireframe", `{"device": "mobile"}`}, {"flowchart", ""}, {"wireframe", nil}} {
		r := render(c.kind, c.spec)
		if msg, _ := r["error"].(string); msg == "" || r["svg"] != nil {
			t.Fatalf("%q 要有 error:%v", c.kind, r)
		}
	}

	// 非成員 403(組織隔離);未登入 401;不存在的組織不是 200
	if code, _ := e.rawDo(bob, "POST", path, nil, map[string]any{"kind": "flowchart", "spec": "graph TD\nA-->B"}); code != 403 {
		t.Fatalf("非成員 %d", code)
	}
	if code, _ := e.rawDo(bob, "POST", "/api/orgs/none/diagram/render", nil, map[string]any{"kind": "flowchart", "spec": "x"}); code == 200 {
		t.Fatal("不存在的組織")
	}
	req, _ := http.NewRequest("POST", e.srv.URL+path, strings.NewReader(`{"kind":"flowchart","spec":"graph TD\nA-->B"}`))
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 401 {
		t.Fatal("未登入", err, resp)
	}

	// 超過 256KiB:413;剛好在上限內的壞描述照常回 {error}
	if code, out := e.rawDo(alice, "POST", path, nil, map[string]any{"kind": "flowchart", "spec": strings.Repeat("A-->B\n", 50000)}); code != 413 || out["error"] == nil {
		t.Fatalf("超大 %d %v", code, out)
	}
	// 壞 JSON:400
	req, _ = http.NewRequest("POST", e.srv.URL+path, bytes.NewReader([]byte(`{"kind":`)))
	req.Header.Set("Authorization", "Bearer "+alice.Token())
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 400 {
		t.Fatal("壞 JSON", err, resp)
	}
}

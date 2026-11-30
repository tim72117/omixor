package server

import (
	"os/exec"
	"strings"
	"testing"

	"omixor-core/module"
)

// 辦公室外掛是單行程外掛:只編進 omixor-local,雲端 omixor-server(與 omixor_minimal)都沒有。
// 這個測試執行檔(server 套件)沒有 import 辦公室外掛(雲端組合),所以同時是「雲端 server 的 mux 沒有辦公室」的驗證;
// 編進本機組合的驗證用 go list 看兩個入口程式的依賴(不能在這個套件 import 外掛:會讓其他測試的模組清單多一個 office)。

// depsOf 入口程式(用 build tags)編進去的套件
func depsOf(t *testing.T, pkg string, tags ...string) string {
	t.Helper()
	args := []string{"list", "-deps", "-f", "{{.ImportPath}}"}
	if len(tags) > 0 {
		args = append(args, "-tags", strings.Join(tags, ","))
	}
	out, err := exec.Command("go", append(args, pkg)...).CombinedOutput()
	if err != nil {
		t.Fatalf("go list %s:%v\n%s", pkg, err, out)
	}
	return string(out)
}

func TestOfficeOnlyInLocalDistribution(t *testing.T) {
	const office = "omixor-core/modules/office\n"
	if !strings.Contains(depsOf(t, "./cmd/omixor-local"), office) {
		t.Error("omixor-local 要編進辦公室外掛")
	}
	if strings.Contains(depsOf(t, "./cmd/omixor-server"), office) {
		t.Error("omixor-server(雲端)不能編進辦公室外掛")
	}
	for _, cmd := range []string{"./cmd/omixor-local", "./cmd/omixor-server"} {
		if strings.Contains(depsOf(t, cmd, "omixor_minimal"), office) {
			t.Errorf("%s 的 omixor_minimal 組合不能有辦公室外掛", cmd)
		}
	}
}

// 雲端組合(這個測試執行檔):沒有辦公室模組、沒有它的路由與工具;雲端啟動檢查不會因它失敗
func TestCloudServerHasNoOfficeRoutes(t *testing.T) {
	if module.Has("office") {
		t.Fatal("這個測試執行檔(雲端組合)不該有辦公室模組")
	}
	if err := module.RejectSingleProcess(DistCloud); err != nil {
		t.Fatal(err)
	}
	if _, ok := module.ToolByName("office_move"); ok {
		t.Fatal("雲端不該有 office_move")
	}
	l, err := OpenLocal(LocalConfig{DatabaseURL: testDB(t), DataDir: t.TempDir(), Token: testTok, User: "tim"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	h := l.Handler()
	for _, r := range [][2]string{
		{"GET", "/api/orgs/default/office/state"}, {"POST", "/api/orgs/default/office/command"}, {"POST", "/api/orgs/default/office/report"},
		{"GET", "/api/orgs/default/office/events"}, {"GET", "/api/orgs/default/office/files/viewer/"},
	} {
		if code, _ := localReq(t, h, r[0], r[1], testTok, nil); code != 404 && code != 405 {
			t.Errorf("沒有辦公室外掛時 %s %s 要 404:%d", r[0], r[1], code)
		}
	}
	_, out := localReq(t, h, "GET", "/api/modules", testTok, nil)
	items, _ := out["result"].([]any)
	for _, it := range items {
		if m, _ := it.(map[string]any); m["id"] == "office" {
			t.Fatalf("模組清單不該有 office:%v", items)
		}
	}
}

package visitors_test

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omixor-core/config"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/modules/visitors"
	"omixor-core/orgcreds"
)

// 不需要資料庫的單元測試:寬鬆解碼、維運設定、模組宣告(網頁、工具、憑證種類)

func fixtureObj() any {
	var v any
	_ = json.Unmarshal([]byte(siteFixture), &v)
	return v
}

func TestDecodeGoStyleOverview(t *testing.T) {
	d, err := visitors.DecodeSiteOverview(fixtureObj())
	if err != nil {
		t.Fatal(err)
	}
	if d.Users != 12 || len(d.Lessons) != 4 {
		t.Fatalf("%+v", d)
	}
	var pl []string
	for _, l := range d.PlayerLessons() {
		pl = append(pl, l.Lesson)
	}
	if strings.Join(pl, ",") != "l0/0.0,l0/0.1" {
		t.Fatal("登入門檻與一般頁面不算課", pl)
	}
	if g := d.Gates(); len(g) != 1 || g[0] != (visitors.SiteCount{Name: "/courses/tools/0", Count: 5}) {
		t.Fatal(g)
	}
	if d.GuestStats.Sources == nil || len(d.GuestStats.Sources) != 0 || len(d.GuestStats.Login.Next) != 0 {
		t.Fatal("Go 的 null slice 要變成空陣列")
	}
	if d.GuestStats.IdleVisits[0].OpenedAt == nil || d.GuestStats.HomeStays[0].LastOpened == nil {
		t.Fatal("帶小數秒的時間也要解得出來")
	}
	if !d.GuestStats.HomePaths[0].Steps[1].Played {
		t.Fatal("played")
	}
	if f := d.Funnel(); f.Tracked != 110 || f.Ready != 101 || f.Played != 42 || f.Bots != 7 || f.Failed != 3 {
		t.Fatalf("%+v", f)
	}
	b, _ := json.Marshal(d)
	if strings.Contains(string(b), "null") {
		t.Fatal("輸出時 null 也是 []:", string(b))
	}
}

func TestDecodeToleratesMissingFields(t *testing.T) {
	d, err := visitors.DecodeSiteOverview(map[string]any{"users": 1.0, "lessons": []any{map[string]any{"lesson": "x"}}, "extraField": true,
		"guests": "很多", "guestStats": map[string]any{"homeVisits": 2.5, "devices": []any{"壞的"}}})
	if err != nil {
		t.Fatal(err)
	}
	if d.Users != 1 || d.Lessons[0].GuestTracked != 0 || d.GuestStats.HomeVisits != 0 || d.Guests != 0 || len(d.GuestStats.Devices) != 0 {
		t.Fatalf("%+v", d)
	}
	if _, err := visitors.DecodeSiteOverview([]any{}); err == nil {
		t.Fatal("最外層不是物件要失敗")
	}
}

func testConfig(env map[string]string) *config.Config {
	return config.LoadFrom(func(k string) string { return env[k] }, config.Server)
}

func TestConfigDefaultsAndValues(t *testing.T) {
	c, err := visitors.ConfigFrom(testConfig(nil))
	if err != nil || len(c.AllowedHosts) != 0 || c.CAFile != "" {
		t.Fatalf("沒設定要是最嚴格的預設:%+v %v", c, err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = visitors.ConfigFrom(testConfig(map[string]string{"OMIXOR_VISITORS_ALLOWED_HOSTS": " Site.Corp.Test , other.corp.test,site.corp.test,", "OMIXOR_VISITORS_CA_FILE": ca}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.AllowedHosts, ",") != "site.corp.test,other.corp.test" || c.CAFile != ca { // 轉小寫、去重
		t.Fatalf("%+v", c)
	}
}

// 格式不對一律回錯誤(伺服器據此拒絕啟動):訊息是中文、指出是哪個變數
func TestConfigRejectsMalformed(t *testing.T) {
	notPEM := filepath.Join(t.TempDir(), "bad.pem")
	_ = os.WriteFile(notPEM, []byte("not a certificate"), 0o600)
	for name, env := range map[string]map[string]string{
		"主機帶 scheme": {"OMIXOR_VISITORS_ALLOWED_HOSTS": "https://site.corp.test"},
		"主機帶連接埠":     {"OMIXOR_VISITORS_ALLOWED_HOSTS": "site.corp.test:8443"},
		"主機帶路徑":      {"OMIXOR_VISITORS_ALLOWED_HOSTS": "site.corp.test/x"},
		"主機有空白":      {"OMIXOR_VISITORS_ALLOWED_HOSTS": "site corp"},
		"CA 檔不存在":    {"OMIXOR_VISITORS_CA_FILE": "/nonexistent/ca.pem"},
		"CA 檔不是 PEM": {"OMIXOR_VISITORS_CA_FILE": notPEM},
	} {
		_, err := visitors.ConfigFrom(testConfig(env))
		if err == nil || !strings.Contains(err.Error(), "OMIXOR_VISITORS_") {
			t.Errorf("%s:要拒絕並指出變數:%v", name, err)
		}
	}
	if _, err := visitors.ParseAllowedHosts("a.test, b.test"); err != nil {
		t.Fatal(err)
	}
}

// 模組宣告:註冊、功能、憑證種類(只有 bearer)、網頁路由(讀寫分類、不含憑證路由)與畫面能力、工具(唯讀、屬於功能)
func TestModuleDeclarations(t *testing.T) {
	if !module.Has(visitors.ModuleID) {
		t.Fatal("模組沒註冊")
	}
	f, ok := model.FeatureByKey("monitoring.visitors")
	if !ok || f.Default || f.Parent != "monitoring" || f.Experimental {
		t.Fatalf("%+v", f)
	}
	k, ok := orgcreds.KindByID("visitors")
	if !ok || len(k.Methods) != 1 || k.Methods[0] != "bearer" {
		t.Fatalf("憑證種類:%+v", k)
	}
	got := map[string]module.WebKind{}
	for _, r := range module.WebRoutes() {
		if strings.Contains(r.Pattern, "/visitors/") {
			got[r.Pattern] = r.Kind
		}
		if strings.Contains(r.Pattern, "credentials") && strings.Contains(r.Pattern, "visitors") {
			t.Fatalf("憑證路由是核心的,不能由模組宣告:%s", r.Pattern)
		}
	}
	const b = "/api/orgs/{org}/integrations/visitors/"
	want := map[string]module.WebKind{"GET " + b + "settings": module.WebRead, "GET " + b + "overview": module.WebRead, "POST " + b + "settings": module.WebWrite}
	if len(got) != len(want) {
		t.Fatalf("網頁路由:%v", got)
	}
	for p, kd := range want {
		if got[p] != kd {
			t.Fatalf("%s:%v", p, got[p])
		}
	}
	caps := module.WebCapabilities()
	if tabs := caps.Tabs["monitoring"]; len(tabs) != 1 || tabs[0] != "visitors" {
		t.Fatalf("畫面能力:%v", caps)
	}
	tool, ok := module.ToolByName("site_visitors")
	if !ok || !tool.ReadOnly || tool.Feature != "monitoring.visitors" || hasCJK(tool.Description+tool.Title) {
		t.Fatalf("工具:%+v", tool)
	}
}

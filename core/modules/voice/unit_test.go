package voice_test

import (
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
	"omixor-core/modules/voice"
	"omixor-core/orgcreds"
)

// 不需要資料庫的單元測試:路徑與網址檢查、diff、維運設定、模組宣告

func TestValidPath(t *testing.T) {
	for p, want := range map[string]bool{
		"web/src/content/live/launch/2.1.voice.json": true, "a.voice.json": true, "a_b-c/d.e.voice.json": true,
		"": false, "x.json": false, "../a.voice.json": false, "a/../b.voice.json": false, "/a.voice.json": false, "a//b.voice.json": false,
		"a/./b.voice.json": false, "a b.voice.json": false, "a\\b.voice.json": false, "a.voice.json\n": false, "a.voice.jsonx": false,
		"é.voice.json": false, strings.Repeat("a", 300) + ".voice.json": false,
	} {
		if got := voice.ValidPath(p); got != want {
			t.Errorf("ValidPath(%q) = %v,要 %v", p, got, want)
		}
	}
}

func TestValidAudioURL(t *testing.T) {
	for u, want := range map[string]bool{
		"https://storage.googleapis.com/shuttle-voice/launch/a.mp3": true,
		"http://storage.googleapis.com/b/o.mp3":                     false,
		"https://storage.googleapis.com/o.mp3":                      false, // 沒有 bucket
		"https://storage.googleapis.com.evil.com/b/o.mp3":           false,
		"https://evil.com/storage.googleapis.com/b/o.mp3":           false,
		"https://storage.googleapis.com@evil.com/b/o.mp3":           false,
		"https://storage.googleapis.com:8443/b/o.mp3":               false,
		"https://storage.googleapis.com/b/o.mp3?x=1":                false,
		"https://storage.googleapis.com/b/o.mp3#f":                  false,
		"https://storage.googleapis.com/b/../o.mp3":                 false,
		"javascript:alert(1)":                                       false, "": false,
	} {
		if got := voice.ValidAudioURL(u); got != want {
			t.Errorf("ValidAudioURL(%q) = %v,要 %v", u, got, want)
		}
	}
}

func TestKindsOf(t *testing.T) {
	for _, c := range []struct {
		caps []string
		want string
	}{{nil, "batch,collect"}, {[]string{}, "batch,collect"}, {[]string{"batch"}, "batch"}, {[]string{"collect", "batch", "batch"}, "collect,batch"},
		{[]string{"teleport"}, ""}, {[]string{"teleport", "collect"}, "collect"}} {
		if got := strings.Join(voice.KindsOf(c.caps), ","); got != c.want {
			t.Errorf("KindsOf(%v) = %q,要 %q", c.caps, got, c.want)
		}
	}
}

func TestUnifiedDiff(t *testing.T) {
	if d, tr := voice.UnifiedDiff("a\nb\n", "a\nb\n"); d != "" || tr {
		t.Fatalf("沒有差異要空:%q", d)
	}
	d, _ := voice.UnifiedDiff("", "x\ny\n")
	if d != "@@ -1,0 +1,2 @@\n+x\n+y\n" {
		t.Fatalf("新檔:%q", d)
	}
	d, _ = voice.UnifiedDiff("a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n", "a\nb\nc\nd\nE\nf\ng\nh\ni\nj\n")
	want := "@@ -2,7 +2,7 @@\n b\n c\n d\n-e\n+E\n f\n g\n h\n"
	if d != want {
		t.Fatalf("改一行(前後各 3 行脈絡):\n%s\n要\n%s", d, want)
	}
	d, _ = voice.UnifiedDiff("a\nb\n", "a\n")
	if d != "@@ -1,2 +1,1 @@\n a\n-b\n" {
		t.Fatalf("刪行:%q", d)
	}
	// 兩段變動、中間隔很遠:兩個區塊
	var a, b []string
	for i := 0; i < 30; i++ {
		a, b = append(a, "l"), append(b, "l")
	}
	a[2], b[2] = "old1", "new1"
	a[25], b[25] = "old2", "new2"
	d, _ = voice.UnifiedDiff(strings.Join(a, "\n")+"\n", strings.Join(b, "\n")+"\n")
	if strings.Count(d, "@@ -") != 2 || !strings.Contains(d, "-old1\n+new1\n") || !strings.Contains(d, "-old2\n+new2\n") {
		t.Fatalf("兩個區塊:\n%s", d)
	}
	// 太長:截斷並標記
	var many []string
	for i := 0; i < 3000; i++ {
		many = append(many, "line")
	}
	d, tr := voice.UnifiedDiff("", strings.Join(many, "\n")+"\n")
	if !tr || strings.Count(d, "\n") > 1600 {
		t.Fatalf("要截斷:truncated=%v lines=%d", tr, strings.Count(d, "\n"))
	}
	// 中間段太大(超過 LCS 格數上限):退化成全刪全加,不會卡住
	var x, y []string
	for i := 0; i < 2500; i++ {
		x, y = append(x, "x"+string(rune('a'+i%26))+strings.Repeat("0", i%7)), append(y, "y"+string(rune('a'+i%26)))
	}
	if d, tr := voice.UnifiedDiff(strings.Join(x, "\n"), strings.Join(y, "\n")); !strings.Contains(d, "-xa") || !tr {
		t.Fatal("大檔 diff 要退化成全刪全加並截斷")
	}
}

func testConfig(env map[string]string) *config.Config {
	return config.LoadFrom(func(k string) string { return env[k] }, config.Server)
}

func TestConfigDefaultsAndValues(t *testing.T) {
	c, err := voice.ConfigFrom(testConfig(nil))
	if err != nil || len(c.AllowedHosts) != 0 || c.CAFile != "" {
		t.Fatalf("沒設定要是最嚴格的預設:%+v %v", c, err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = voice.ConfigFrom(testConfig(map[string]string{"OMIXOR_VOICE_ALLOWED_HOSTS": " Site.Corp.Test , other.corp.test,site.corp.test,", "OMIXOR_VOICE_CA_FILE": ca}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.AllowedHosts, ",") != "site.corp.test,other.corp.test" || c.CAFile != ca {
		t.Fatalf("%+v", c)
	}
}

func TestConfigRejectsMalformed(t *testing.T) {
	notPEM := filepath.Join(t.TempDir(), "bad.pem")
	_ = os.WriteFile(notPEM, []byte("not a certificate"), 0o600)
	for name, env := range map[string]map[string]string{
		"主機帶 scheme": {"OMIXOR_VOICE_ALLOWED_HOSTS": "https://site.corp.test"},
		"主機帶連接埠":     {"OMIXOR_VOICE_ALLOWED_HOSTS": "site.corp.test:8443"},
		"主機帶路徑":      {"OMIXOR_VOICE_ALLOWED_HOSTS": "site.corp.test/x"},
		"主機有空白":      {"OMIXOR_VOICE_ALLOWED_HOSTS": "site corp"},
		"CA 檔不存在":    {"OMIXOR_VOICE_CA_FILE": "/nonexistent/ca.pem"},
		"CA 檔不是 PEM": {"OMIXOR_VOICE_CA_FILE": notPEM},
	} {
		_, err := voice.ConfigFrom(testConfig(env))
		if err == nil || !strings.Contains(err.Error(), "OMIXOR_VOICE_") {
			t.Errorf("%s:要拒絕並指出變數:%v", name, err)
		}
	}
}

// 模組宣告:註冊、功能、憑證種類、網頁路由(讀寫分類、發佈有限頻群組、不含代理路由與憑證路由)與畫面能力、工具
func TestModuleDeclarations(t *testing.T) {
	if !module.Has(voice.ModuleID) {
		t.Fatal("模組沒註冊")
	}
	f, ok := model.FeatureByKey("pipelines.voice")
	if !ok || f.Default || f.Parent != "pipelines" {
		t.Fatalf("%+v", f)
	}
	k, ok := orgcreds.KindByID("voice")
	if !ok || len(k.Methods) != 1 || k.Methods[0] != "bearer" {
		t.Fatalf("憑證種類:%+v", k)
	}
	got := map[string]module.WebRoute{}
	for _, r := range module.WebRoutes() {
		if strings.Contains(r.Pattern, "/voice/") {
			got[r.Pattern] = r
		}
		if strings.Contains(r.Pattern, "credentials") && strings.Contains(r.Pattern, "voice") {
			t.Fatalf("憑證路由是核心的,不能由模組宣告:%s", r.Pattern)
		}
		if strings.Contains(r.Pattern, "/agent/") {
			t.Fatalf("代理路由不能開放給瀏覽器:%s", r.Pattern)
		}
	}
	const b = "/api/orgs/{org}/integrations/voice/"
	want := map[string]module.WebKind{
		"GET " + b + "settings": module.WebRead, "GET " + b + "jobs": module.WebRead, "GET " + b + "jobs/{id}": module.WebRead,
		"POST " + b + "settings": module.WebWrite, "POST " + b + "jobs": module.WebWrite, "POST " + b + "jobs/{id}/cancel": module.WebWrite,
		"POST " + b + "jobs/{id}/retry": module.WebWrite, "POST " + b + "jobs/{id}/discard": module.WebWrite,
		"POST " + b + "jobs/{id}/publish": module.WebPublish,
	}
	if len(got) != len(want) {
		t.Fatalf("網頁路由:%v", got)
	}
	for p, kd := range want {
		if got[p].Kind != kd {
			t.Fatalf("%s:%v", p, got[p].Kind)
		}
	}
	if got["POST "+b+"jobs/{id}/publish"].Throttle != "voice-publish" {
		t.Fatalf("發佈要有限頻群組:%+v", got["POST "+b+"jobs/{id}/publish"])
	}
	caps := module.WebCapabilities()
	if tabs := caps.Tabs["pipelines"]; len(tabs) != 1 || tabs[0] != "voice" {
		t.Fatalf("畫面能力:%v", caps)
	}
	jobs, ok := module.ToolByName("voice_jobs")
	if !ok || !jobs.ReadOnly || jobs.Feature != "pipelines.voice" || hasCJK(jobs.Description+jobs.Title) {
		t.Fatalf("voice_jobs:%+v", jobs)
	}
	if _, ok := module.ToolByName("voice_publish"); ok {
		t.Fatal("不能有發佈工具")
	}
	if !strings.Contains(voice.MigrationSQL(), "omixor_voice_jobs") {
		t.Fatal("遷移")
	}
}

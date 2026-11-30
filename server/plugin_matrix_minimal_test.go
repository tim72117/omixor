//go:build omixor_minimal

package server

import (
	"testing"

	"omixor-core/model"
	"omixor-core/module"
)

// 最小組合(go test -tags omixor_minimal -run Minimal):五個外掛與 integrations 都沒編進來:
// 模組清單是空的、GET /api/modules 空、它們的功能 key 不存在
func TestMinimalNoPlugins(t *testing.T) {
	for _, id := range []string{"integrations", "jira", "visitors", "voice", "facebook", "office"} {
		if module.Has(id) {
			t.Fatal("最小組合不該有", id)
		}
	}
	for _, k := range []string{"development.repos", "pipelines.voice", "monitoring.visitors", "automation.facebook"} {
		if _, ok := model.FeatureByKey(k); ok {
			t.Fatal("最小組合不該有功能", k)
		}
	}
	l, err := OpenLocal(LocalConfig{DatabaseURL: testDB(t), DataDir: t.TempDir(), Token: testTok, User: "tim"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	code, out := localReq(t, l.Handler(), "GET", "/api/modules", testTok, nil)
	if items, _ := out["result"].([]any); code != 200 || len(items) != 0 {
		t.Fatalf("%d %v", code, out)
	}
}

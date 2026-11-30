//go:build !omixor_minimal

package server

// 外掛驗收矩陣(預設發行組合):server 測試的執行檔編進 server 發行組合的全部外掛(office 除外,它只在本機組合)

import (
	"sort"
	"strings"
	"testing"

	"omixor-core/module"

	_ "omixor-core/modules/facebook"
	_ "omixor-core/modules/jira"
	_ "omixor-core/modules/visitors"
	_ "omixor-core/modules/voice"
)

// GET /api/modules 列出 integrations、jira、visitors、voice、facebook,功能 key 都在;office 不在
func TestDefaultDistributionListsPlugins(t *testing.T) {
	l, err := OpenLocal(LocalConfig{DatabaseURL: testDB(t), DataDir: t.TempDir(), Token: testTok, User: "tim"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	code, out := localReq(t, l.Handler(), "GET", "/api/modules", testTok, nil)
	items, _ := out["result"].([]any)
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	var ids []string
	feats := map[string]bool{}
	for _, it := range items {
		m := it.(map[string]any)
		ids = append(ids, m["id"].(string))
		fs, _ := m["features"].([]any)
		for _, f := range fs {
			feats[f.(string)] = true
		}
	}
	sort.Strings(ids)
	if got, want := strings.Join(ids, ","), "facebook,integrations,jira,visitors,voice"; got != want {
		t.Fatalf("模組:%s,預期 %s", got, want)
	}
	for _, k := range []string{"development.repos", "pipelines.voice", "monitoring.visitors", "automation.facebook"} {
		if !feats[k] {
			t.Fatalf("模組資訊少了功能 %s:%v", k, feats)
		}
	}
	if module.Has("office") {
		t.Fatal("server 發行組合不該有 office")
	}
}

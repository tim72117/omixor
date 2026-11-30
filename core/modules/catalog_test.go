package modules_test

// 外掛目錄的驗收:預設發行組合(server 與本機)編進來的外掛、它們擁有的功能 key、單行程外掛。
// 這個測試套件把預設組合全部 import 進來(和 server/cmd/*/modules.go 的清單一致),所以看得到完整的功能清單。

import (
	"strings"
	"testing"

	"omixor-core/model"
	"omixor-core/module"

	_ "omixor-core/modules/facebook"
	_ "omixor-core/modules/integrations"
	_ "omixor-core/modules/jira"
	_ "omixor-core/modules/office"
	_ "omixor-core/modules/visitors"
	_ "omixor-core/modules/voice"
)

// 六個外掛都登記了,id 與預期一致(依 id 排序)
func TestPluginsRegistered(t *testing.T) {
	got := strings.Join(module.IDs(), ",")
	if want := "facebook,integrations,jira,office,visitors,voice"; got != want {
		t.Fatalf("已登記的外掛:%s,預期 %s", got, want)
	}
}

// 從核心搬到外掛的三個功能:key、所屬頁面、預設值都和搬之前一樣;分別由對應的外掛擁有(Module.Features)
func TestMovedFeatureKeysUnchanged(t *testing.T) {
	cases := []struct {
		key, parent, owner string
		def                bool
	}{
		{"pipelines.voice", "pipelines", "voice", false},
		{"monitoring.visitors", "monitoring", "visitors", false},
		{"automation.facebook", "automation", "facebook", true},
	}
	for _, c := range cases {
		f, ok := model.FeatureByKey(c.key)
		if !ok || f.Parent != c.parent || f.Default != c.def || f.Edition != model.EditionStable || f.Experimental || f.Required {
			t.Fatalf("%s:%+v", c.key, f)
		}
		owned := false
		for _, m := range module.All() {
			for _, mf := range m.Features {
				if mf.Key == c.key {
					owned = m.ID == c.owner
				}
			}
		}
		if !owned {
			t.Fatalf("%s 應該由 %s 擁有", c.key, c.owner)
		}
	}
	if _, ok := model.FeatureByKey("development.repos"); !ok {
		t.Fatal("integrations 的功能還在")
	}
}

// 完整組合下,功能清單的規則成立:正式版的頁面都有正式版的分頁(核心的 TestFeatureCatalog 只有核心時略過 pipelines、monitoring)
func TestFullCatalogStablePagesHaveStableTabs(t *testing.T) {
	for _, p := range model.Features {
		if p.Parent != "" || p.Edition != model.EditionStable {
			continue
		}
		has, stable := false, false
		for _, c := range model.Features {
			if c.Parent == p.Key {
				has = true
				stable = stable || c.Edition == model.EditionStable
			}
		}
		if has && !stable {
			t.Fatalf("正式版的頁面 %s 要有正式版的分頁", p.Key)
		}
	}
}

// office 宣告單行程:雲端發行拒絕並在錯誤訊息點名 office,本機發行放行;
// 其他四個外掛不是單行程(所以雲端 server 可以掛)
func TestOfficeSingleProcess(t *testing.T) {
	err := module.RejectSingleProcess("cloud")
	if err == nil || !strings.Contains(err.Error(), "office") {
		t.Fatalf("雲端要拒絕 office:%v", err)
	}
	for _, id := range []string{"jira", "visitors", "voice", "facebook", "integrations"} {
		if strings.Contains(err.Error(), id) {
			t.Fatalf("%s 不是單行程外掛:%v", id, err)
		}
	}
	if err := module.RejectSingleProcess("local"); err != nil {
		t.Fatalf("本機要放行:%v", err)
	}
}

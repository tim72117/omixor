package api_test

import (
	"testing"

	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// 外掛(voice、visitors、facebook)沒編進來時:它們的功能 key 不存在,組織以前存的值保留在資料庫、但不出現在清單、不生效,
// 也不會因為改別的功能而被洗掉;直接去改這些 key 是 400(沒有這個功能)
func TestStoredPluginFeatureKeysKeptAndIgnored(t *testing.T) {
	pluginKeys := []string{"pipelines.voice", "monitoring.visitors", "automation.facebook"}
	for _, k := range pluginKeys {
		if _, ok := model.FeatureByKey(k); ok {
			t.Fatal("core/api 的測試不該編進外掛:", k)
		}
	}
	if n := len(module.All()); n != 0 {
		t.Fatal("core/api 的測試不該編進任何外掛:", module.IDs())
	}
	e := newEnv(t)
	boss := e.login("evo-boss")
	if _, err := boss.CreateOrg("o1", "組織一"); err != nil {
		t.Fatal(err)
	}
	stored := map[string]bool{"pipelines.voice": true, "monitoring.visitors": true, "automation.facebook": false, "channels": false}
	if err := e.st.SaveSystemSettings("o1", model.OrgSystemSettings{Features: stored}); err != nil {
		t.Fatal(err)
	}
	ss, err := boss.GetSystemSettings("o1")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range ss.Features {
		for _, k := range pluginKeys {
			if f.Key == k {
				t.Fatal("組織層清單不該有", k)
			}
		}
	}
	for _, k := range pluginKeys {
		if _, ok := ss.ServerFeatures[k]; ok {
			t.Fatal("系統層清單不該有", k)
		}
		if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{k: true}}); status(err) != 400 {
			t.Fatal("沒編進來的功能不能改", k, err)
		}
	}
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"incidents.stats": false}}); err != nil {
		t.Fatal(err)
	}
	got, err := e.st.GetSystemSettings("o1")
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range stored {
		if gv, ok := got.Features[k]; !ok || gv != v {
			t.Fatalf("存著的 %s 要保留:%v", k, got.Features)
		}
	}
}

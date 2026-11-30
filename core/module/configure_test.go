package module_test

import (
	"errors"
	"strings"
	"testing"

	"omixor-core/config"
	"omixor-core/module"
)

// ConfigureAll:依 id 順序呼叫每個模組的 Configure(沒有的略過);第一個錯誤中止,訊息註明模組 id 並保留原因
func TestConfigureAll(t *testing.T) {
	var calls []string
	ok := func(id string) module.Module {
		return module.Module{ID: id, Configure: func(*config.Config) error { calls = append(calls, id); return nil }}
	}
	module.RegisterForTest(t, ok("cfg-a"))
	module.RegisterForTest(t, module.Module{ID: "cfg-none"})
	module.RegisterForTest(t, module.Module{ID: "cfg-z", Configure: func(*config.Config) error { calls = append(calls, "cfg-z"); return errors.New("格式不對") }})
	module.RegisterForTest(t, ok("cfg-zz"))

	err := module.ConfigureAll(config.LoadFrom(func(string) string { return "" }, config.Server))
	if err == nil || !strings.Contains(err.Error(), "cfg-z") || !strings.Contains(err.Error(), "格式不對") {
		t.Fatalf("錯誤要註明模組與原因:%v", err)
	}
	if strings.Join(calls, ",") != "cfg-a,cfg-z" {
		t.Fatalf("第一個錯誤就中止:%v", calls)
	}
}

package module_test

import (
	"testing"

	"omixor-core/module"
)

func fn(module.ToolCall) (any, error) { return "ok", nil }

func mustPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s 要 panic", what)
		}
	}()
	f()
}

func TestToolsRegistryAndCleanup(t *testing.T) {
	if len(module.Tools()) != 0 {
		t.Fatal("測試開始時不該有模組工具")
	}
	t.Run("registered", func(t *testing.T) {
		module.RegisterForTest(t, module.Module{ID: "fake", Tools: []module.ModuleTool{
			{Name: "fake_read", ReadOnly: true, Fn: fn},
			{Name: "fake_write", Fn: fn},
		}})
		if got := module.Tools(); len(got) != 2 || got[0].Name != "fake_read" || got[1].Name != "fake_write" {
			t.Fatalf("順序要照宣告:%v", got)
		}
		if x, ok := module.ToolByName("fake_write"); !ok || x.ReadOnly {
			t.Fatal("工具預設不是唯讀")
		}
		if x, ok := module.ToolByName("fake_read"); !ok || !x.ReadOnly {
			t.Fatal("fake_read 要是唯讀")
		}
	})
	// 子測試結束就拿掉:沒編進來的模組,工具不存在
	if _, ok := module.ToolByName("fake_read"); ok || module.Has("fake") {
		t.Fatal("Cleanup 要把假模組拿掉")
	}
}

func TestToolRegistrationErrorsPanic(t *testing.T) {
	module.RegisterForTest(t, module.Module{ID: "a", Tools: []module.ModuleTool{{Name: "a_tool", Fn: fn}}})
	mustPanic(t, "名稱空白", func() { module.Register(module.Module{ID: "b", Tools: []module.ModuleTool{{Fn: fn}}}) })
	mustPanic(t, "沒有實作", func() { module.Register(module.Module{ID: "b", Tools: []module.ModuleTool{{Name: "b_tool"}}}) })
	mustPanic(t, "和其他模組重複", func() { module.Register(module.Module{ID: "b", Tools: []module.ModuleTool{{Name: "a_tool", Fn: fn}}}) })
	mustPanic(t, "同一模組內重複", func() {
		module.Register(module.Module{ID: "b", Tools: []module.ModuleTool{{Name: "x", Fn: fn}, {Name: "x", Fn: fn}}})
	})
	mustPanic(t, "和核心工具同名", func() { module.Register(module.Module{ID: "b", Tools: []module.ModuleTool{{Name: "issues", Fn: fn}}}) })
	if module.Has("b") {
		t.Fatal("註冊失敗的模組不能留在清單")
	}
}

package api

import (
	"testing"
	"time"
)

// 同時渲染的名額滿了回 429、名額會歸還;渲染器 panic 不弄垮伺服器、回通用錯誤
func TestRenderLimited(t *testing.T) {
	block := make(chan struct{})
	started := make(chan struct{}, diagramSlots)
	for i := 0; i < diagramSlots; i++ {
		go renderLimited(func() map[string]any { started <- struct{}{}; <-block; return nil })
	}
	for i := 0; i < diagramSlots; i++ {
		<-started
	}
	if _, err := renderLimited(func() map[string]any { return nil }); err != errDiagramBusy {
		t.Fatalf("名額滿了要 429:%v", err)
	}
	close(block)
	deadline := time.Now().Add(2 * time.Second)
	for len(diagramSem) > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(diagramSem) != 0 {
		t.Fatal("名額沒歸還")
	}
	out, err := renderLimited(func() map[string]any { panic("boom") })
	if err != nil || out["error"] == nil || out["error"] == "boom" {
		t.Fatal(out, err)
	}
	if out, err := renderLimited(func() map[string]any { return map[string]any{"ok": 1} }); err != nil || out["ok"] != 1 {
		t.Fatal(out, err)
	}
}

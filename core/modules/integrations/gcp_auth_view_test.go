package integrations

import (
	"context"
	"testing"
)

// 組織沒有 GCP 憑證、伺服器也沒開放任何專案給它用執行身分:不能回 "adc"(畫面會說「不需要組織憑證」)
func TestGCPSettingsAuthWithoutCredentialOrAllowList(t *testing.T) {
	e := newGCPEnv(t)
	e.deps.Allow = GCPAllowList{}
	e.r = newGCPReader(e.deps)
	v, err := e.r.GetSettings(context.Background(), e.alice, "o1")
	if err != nil || v.Auth != "none" || len(v.AllowedProjects) != 0 {
		t.Fatalf("要是 none:%+v %v", v, err)
	}
}

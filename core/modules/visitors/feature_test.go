package visitors_test

import (
	"strings"
	"testing"

	"omixor-core/service"
)

// 功能關掉時 REST 統計也 403(和 MCP site_visitors 一致),不連網站;設定照常能讀能改
func TestRESTFeatureGate(t *testing.T) {
	e, boss, alice := newEnv(t, true)
	e.setup(boss)
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"monitoring.visitors": false}}); err != nil {
		t.Fatal(err)
	}
	const base = "/api/orgs/o1/integrations/visitors/"
	n := e.site.hitCount()
	code, out := e.as(alice, "GET", base+"overview", "")
	if code != 403 || !strings.Contains(out, "monitoring.visitors") || e.site.hitCount() != n {
		t.Fatalf("%d %s", code, out)
	}
	if code, out = e.as(boss, "GET", base+"settings", ""); code != 200 {
		t.Fatalf("設定照常:%d %s", code, out)
	}
	if code, out = e.as(boss, "POST", base+"settings", `{"name":"x"}`); code != 200 {
		t.Fatalf("改設定照常:%d %s", code, out)
	}
}

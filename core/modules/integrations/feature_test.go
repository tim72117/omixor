package integrations_test

import (
	"strings"
	"testing"

	"omixor-core/service"
)

// 功能關掉時 REST 的唯讀資料也 403(和 MCP 工具一致),不連上游;設定照常
func TestRESTFeatureGate(t *testing.T) {
	x := newE2E(t)
	x.setupAll()
	if _, err := x.svc.SaveSystemSettings(x.principal(x.boss), "o1", service.SystemSettingsInput{Features: map[string]bool{"development.repos": false, "infrastructure.gcp": false}}); err != nil {
		t.Fatal(err)
	}
	const base = "/api/orgs/o1/integrations/"
	before := len(x.net.hosts)
	for path, key := range map[string]string{
		"github/overview": "development.repos", "github/runs?repo=acme/web": "development.repos", "github/pull?repo=acme/web&number=1": "development.repos",
		"gitlab/overview": "development.repos", "gitlab/mr?project=web/app&iid=1": "development.repos",
		"gcp/overview": "infrastructure.gcp", "gcp/logs?service=api": "infrastructure.gcp", "gcp/metrics?service=api": "infrastructure.gcp",
	} {
		code, out := x.get(x.alice, base+path)
		if code != 403 || !strings.Contains(out, key+" feature is turned off") {
			t.Errorf("%s:%d %s", path, code, out)
		}
	}
	if len(x.net.hosts) != before {
		t.Errorf("功能關掉不該連上游:%v", x.net.hosts[before:])
	}
	for _, path := range []string{"github", "gitlab", "gcp/settings"} {
		if code, out := x.get(x.boss, base+path); code != 200 {
			t.Errorf("設定 %s 照常:%d %s", path, code, out)
		}
	}
}

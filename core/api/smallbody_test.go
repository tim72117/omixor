package api_test

import (
	"strings"
	"testing"
)

// 免登入端點只收小請求(readSmall)
func TestLoginEndpointsRejectLargeBody(t *testing.T) {
	e := newEnv(t)
	big := `{"token":"evo-boss","device":"` + strings.Repeat("x", 17<<10) + `"}`
	for _, path := range []string{"/api/auth/evoleap", "/api/auth/ldap", "/api/auth/pair/claim", "/api/auth/gitlab", "/api/auth/gitlab/start"} {
		code, out := postJSON(t, e.srv.URL+path, big, "")
		if msg, _ := out["error"].(string); code != 400 || !strings.Contains(msg, "too large") {
			t.Errorf("%s:要 400 too large,實際 %d %v", path, code, out)
		}
	}
}

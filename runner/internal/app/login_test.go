package app

import (
	"bytes"
	"strings"
	"testing"
)

// login 的旗標原樣交給 omixor CLI(--ldap 認得;和 --gitlab 同時給由 CLI 拒絕,不會連任何伺服器)
func TestLoginPassesLDAPThrough(t *testing.T) {
	var b bytes.Buffer
	err := Run([]string{"login", "--ldap", "--gitlab", "--server", "http://127.0.0.1:1"}, &b, &b)
	if err == nil || !strings.Contains(err.Error(), "--ldap") {
		t.Fatal(err)
	}
}

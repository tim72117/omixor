package cli

import (
	"bytes"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omixor-core/api"
	"omixor-core/ldapauth/ldaptest"
	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/storetest"
)

// stdinFrom 把標準輸入換成給定內容的管線(不是終端機)
func stdinFrom(t *testing.T, content string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, content)
	_ = w.Close()
	orig := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = orig; _ = r.Close() })
}

// login --ldap:帳密由標準輸入讀、換 token 存起來、密碼不印出來;orgs delete 要確認 id,權限由伺服器判斷
func TestLDAPLoginAndOrgDelete(t *testing.T) {
	st := storetest.New(t)
	svc := &service.Service{Store: st, TTL: time.Hour, LDAPAdmins: []string{"root"}, LDAP: &ldaptest.Directory{Users: map[string]ldaptest.Entry{
		"root":  {PW: "pw-root-secret", Name: "Root", Mail: "root@x"},
		"carol": {PW: "pw-carol-secret", Name: "Carol", Mail: "carol@x"},
	}}}
	srv := httptest.NewServer(api.New(svc).Handler())
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("OMIXOR_CONFIG_DIR", dir)
	t.Setenv("OMIXOR_CREDENTIALS", filepath.Join(dir, "cred.json"))
	t.Setenv("OMIXOR_SERVER", srv.URL)
	run := func(stdin string, args ...string) (string, error) {
		stdinFrom(t, stdin)
		var b bytes.Buffer
		err := Run(args, &b)
		return b.String(), err
	}
	for _, args := range [][]string{{"login", "--ldap", "--gitlab"}, {"login", "--ldap", "--password", "x"}} {
		if _, err := run("", args...); err == nil {
			t.Fatal("要被拒絕", args)
		}
	}
	out, err := run("root\nwrong-secret\n", "login", "--ldap")
	if err == nil || strings.Contains(out+err.Error(), "wrong-secret") || loadCred(srv.URL).Token != "" {
		t.Fatal("密碼錯不能登入,也不能印密碼", out, err)
	}
	if _, err := run("", "login", "--ldap", "--username", "root"); err == nil {
		t.Fatal("沒有密碼要失敗")
	}
	out, err = run("root\npw-root-secret\n", "login", "--ldap")
	if err != nil || !strings.Contains(out, "已登入") || strings.Contains(out, "pw-root-secret") || loadCred(srv.URL).Token == "" {
		t.Fatal(out, err)
	}

	if _, err := run("", "orgs", "create", "doomed"); err != nil {
		t.Fatal(err)
	}
	exists := func() bool { _, err := st.GetOrg("doomed"); return err == nil }
	for _, c := range []struct {
		stdin string
		args  []string
	}{
		{"", []string{"orgs", "delete", "doomed"}},
		{"nope\n", []string{"orgs", "delete", "doomed"}},
		{"", []string{"orgs", "delete", "doomed", "--confirm", "other"}},
		{"", []string{"orgs", "delete"}},
	} {
		if _, err := run(c.stdin, c.args...); err == nil || !exists() {
			t.Fatal("沒有確認不能刪", c, err)
		}
	}
	// 不是伺服器管理員:伺服器拒絕
	if _, err := run("pw-carol-secret\n", "login", "--ldap", "--username", "carol"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMember(model.Member{Org: "doomed", UserID: userID(t, st.UserByEmail, "carol@x"), Role: "admin", AddedAt: model.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := run("", "orgs", "delete", "doomed", "--confirm", "doomed"); err == nil || !exists() {
		t.Fatal("組織管理員不能刪組織", err)
	}
	if _, err := run("pw-root-secret\n", "login", "--ldap", "--username", "root"); err != nil {
		t.Fatal(err)
	}
	if out, err := run("doomed\n", "orgs", "delete", "doomed"); err != nil || exists() || !strings.Contains(out, "已刪除") {
		t.Fatal(out, err)
	}
}

func userID(t *testing.T, find func(string) (*model.User, error), email string) string {
	t.Helper()
	u, err := find(email)
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

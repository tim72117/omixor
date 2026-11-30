package ldapauth

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/go-ldap/ldap/v3"
)

func TestDescribeHasNoSecrets(t *testing.T) {
	a, err := New(Config{URL: "ldap://user:urlpw@h:389", StartTLS: true, BindDN: "cn=svc,dc=x", BindPassword: "bindpw", BaseDN: "dc=x", RequiredGroup: "cn=g,dc=x"})
	if err != nil {
		t.Fatal(err)
	}
	d := a.Describe()
	if d.Server != "ldap://h:389" || d.Encryption != EncryptionStartTLS || !d.VerifyCert || !d.ServiceAccount || !d.RequiredGroup {
		t.Fatalf("%+v", d)
	}
	b, _ := json.Marshal(d)
	for _, bad := range []string{"urlpw", "bindpw", "cn=svc", "cn=g"} {
		if strings.Contains(string(b), bad) {
			t.Fatalf("不能帶 %s:%s", bad, b)
		}
	}
}

func TestCheck(t *testing.T) {
	search := errors.New("no such object")
	c := &recConn{search: func(*ldap.SearchRequest) (*ldap.SearchResult, error) { return nil, search }}
	a := recAuth(t, Config{URL: "ldaps://h:636", BindDN: "cn=svc,dc=x", BindPassword: "pw", BaseDN: "dc=x"}, c)
	var se *StageError
	if err := a.Check(); !errors.As(err, &se) || se.Stage != StageSearch {
		t.Fatalf("搜尋起點讀不到:%v", err)
	}
	c.search = func(*ldap.SearchRequest) (*ldap.SearchResult, error) { return &ldap.SearchResult{}, nil }
	if err := a.Check(); err != nil {
		t.Fatal(err)
	}
	// 沒有服務帳號:只連線,不 bind
	d := &recConn{}
	b := recAuth(t, Config{URL: "ldaps://h:636", UserDNTemplate: "%s@x"}, d)
	if err := b.Check(); err != nil || len(d.binds) != 0 {
		t.Fatal(err, d.binds)
	}
}

package store

import (
	"errors"
	"strings"
	"testing"
)

// 組織的整合憑證:讀寫整列取代、(org, kind) 互相隔離、列表不含密文、kind 限三種、刪組織一併刪除、SwapOrgSecretSealed 只在密文沒變時換
func suiteOrgSecrets(t *testing.T, impl storeImpl) {
	s := impl.open(t)
	newOrg(t, s, "o1", "o2")
	at := mt("2026-11-13T01:02:03Z")
	chkAt := mt("2026-11-13T02:00:00Z")
	gh := OrgSecret{OrgSecretMeta: OrgSecretMeta{Org: "o1", Kind: "github", Method: "pat", KeyID: "k1", Hint: "wxyz", Account: "octo",
		Scopes: []string{"repo", "read:org"}, CheckedAt: &chkAt, UpdatedAt: at, SetBy: "act1"}, Sealed: "v2:k1:SEALED-GH"}

	_, err := s.GetOrgSecret("o1", "github")
	wantNotFound(t, "沒存過", err)
	chk(t, s.SaveOrgSecret(gh))
	got, err := s.GetOrgSecret("o1", "github")
	chk(t, err)
	sameJSON(t, "讀回", got, &gh)

	// (org, kind) 隔離
	chk(t, s.SaveOrgSecret(OrgSecret{OrgSecretMeta: OrgSecretMeta{Org: "o1", Kind: "gitlab", Method: "pat", UpdatedAt: at}, Sealed: "v2:k1:SEALED-GL"}))
	chk(t, s.SaveOrgSecret(OrgSecret{OrgSecretMeta: OrgSecretMeta{Org: "o2", Kind: "github", Method: "pat", UpdatedAt: at}, Sealed: "v2:k1:SEALED-O2"}))
	for _, c := range []struct{ org, kind, sealed string }{{"o1", "github", "SEALED-GH"}, {"o1", "gitlab", "SEALED-GL"}, {"o2", "github", "SEALED-O2"}} {
		g, err := s.GetOrgSecret(c.org, c.kind)
		chk(t, err)
		if !strings.HasSuffix(g.Sealed, c.sealed) {
			t.Fatalf("%s/%s 讀到別人的:%s", c.org, c.kind, g.Sealed)
		}
	}
	_, err = s.GetOrgSecret("o2", "gitlab")
	wantNotFound(t, "o2 沒有 gitlab", err)

	// 列表:依 kind 排序、沒有密文(型別上就沒有欄位)、沒有憑證的組織是空陣列、scopes 沒有時是 []
	l, err := s.ListOrgSecretMeta("o1")
	chk(t, err)
	if len(l) != 2 || l[0].Kind != "github" || l[1].Kind != "gitlab" || l[0].Hint != "wxyz" || l[0].CheckedAt == nil || l[1].CheckedAt != nil || l[1].Scopes == nil {
		t.Fatalf("%+v", l)
	}
	if l, err := s.ListOrgSecretMeta("nope"); err != nil || l == nil || len(l) != 0 {
		t.Fatalf("要是空陣列:%#v %v", l, err)
	}
	refs, err := s.ListOrgSecretRefs()
	chk(t, err)
	if len(refs) != 3 || refs[0] != (OrgSecretRef{"o1", "github"}) {
		t.Fatalf("%+v", refs)
	}

	// 整列取代:驗證結果與密文一起被換掉
	gh2 := gh
	gh2.Sealed, gh2.Hint, gh2.CheckedAt, gh2.CheckError = "v2:k1:SEALED-NEW", "abcd", nil, "bad credentials"
	chk(t, s.SaveOrgSecret(gh2))
	got, _ = s.GetOrgSecret("o1", "github")
	sameJSON(t, "整列取代", got, &gh2)

	// Swap:密文沒變才換,只動 sealed 與 key_id
	ok, err := s.SwapOrgSecretSealed("o1", "github", "v2:k1:STALE", "v2:k2:X", "k2")
	if err != nil || ok {
		t.Fatalf("密文已變不該換:%v %v", ok, err)
	}
	ok, err = s.SwapOrgSecretSealed("o1", "github", "v2:k1:SEALED-NEW", "v2:k2:X", "k2")
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	got, _ = s.GetOrgSecret("o1", "github")
	if got.Sealed != "v2:k2:X" || got.KeyID != "k2" || got.Hint != "abcd" || got.CheckError != "bad credentials" {
		t.Fatalf("只該換 sealed 與 key_id:%+v", got)
	}

	// kind 只看格式(小寫英數底線、字母開頭、2 到 32 字);組織不存在回 ErrBadRef
	for _, k := range []string{"jira", "a_b"} {
		chk(t, s.SaveOrgSecret(OrgSecret{OrgSecretMeta: OrgSecretMeta{Org: "o1", Kind: k, Method: "x"}, Sealed: "x"}))
		chk(t, s.DeleteOrgSecret("o1", k))
	}
	for _, k := range []string{"", "GitHub", "1x", "a", "a-b", "_ab", strings.Repeat("a", 33)} {
		if err := s.SaveOrgSecret(OrgSecret{OrgSecretMeta: OrgSecretMeta{Org: "o1", Kind: k, Method: "x"}, Sealed: "x"}); err == nil {
			t.Fatalf("kind %q 不該能存", k)
		}
		if _, err := s.GetOrgSecret("o1", k); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("kind %q 要是參數錯誤:%v", k, err)
		}
	}
	if err := s.SaveOrgSecret(OrgSecret{OrgSecretMeta: OrgSecretMeta{Org: "ghost", Kind: "gcp", Method: "x"}, Sealed: "x"}); !errors.Is(err, ErrBadRef) {
		t.Fatalf("組織不存在要 ErrBadRef:%v", err)
	}

	// 刪除只刪那一筆;刪兩次 ErrNotFound;刪組織一併刪
	chk(t, s.DeleteOrgSecret("o1", "github"))
	wantNotFound(t, "刪兩次", s.DeleteOrgSecret("o1", "github"))
	if _, err := s.GetOrgSecret("o1", "gitlab"); err != nil {
		t.Fatal("只該刪一筆", err)
	}
	chk(t, s.DeleteOrg("o1"))
	if l, _ := s.ListOrgSecretMeta("o1"); len(l) != 0 {
		t.Fatal("刪組織要一併刪憑證", l)
	}
	if g, err := s.GetOrgSecret("o2", "github"); err != nil || g == nil {
		t.Fatal("別的組織不受影響", err)
	}
}

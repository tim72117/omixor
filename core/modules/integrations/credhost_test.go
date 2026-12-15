package integrations_test

import (
	"testing"

	"omixor-core/modules/integrations"
	"omixor-core/orgcreds"
	"omixor-core/store"
)

func saveSecret(t *testing.T, st *store.PG, kind string) {
	t.Helper()
	s := store.OrgSecret{Sealed: "sealed", OrgSecretMeta: store.OrgSecretMeta{Org: "o1", Kind: kind, Method: "pat", KeyID: "k"}}
	if err := st.SaveOrgSecret(s); err != nil {
		t.Fatal(err)
	}
}

func hasSecret(st *store.PG, kind string) bool {
	_, err := st.GetOrgSecret("o1", kind)
	return err == nil
}

// GitLab 網址換了主機(沒設 = gitlab.com)要刪掉舊權杖,其他種類不動
func TestGitLabHostChangeDropsCredential(t *testing.T) {
	svc, st, boss, _, _ := chainEnv(t)
	saveSecret(t, st, integrations.CredGitHub)
	saveSecret(t, st, integrations.CredGitLab)
	save := func(base string) {
		t.Helper()
		if _, err := svc.SaveGitLabSettings(boss, "o1", integrations.GitLabSettingsInput{BaseURL: &base}); err != nil {
			t.Fatal(err)
		}
	}
	for _, same := range []string{"", "https://GitLab.com/", "https://gitlab.com/api/v4"} {
		save(same)
		if !hasSecret(st, integrations.CredGitLab) {
			t.Fatalf("%q 還是 gitlab.com,不該刪", same)
		}
	}
	for _, moved := range []string{"https://gl.example.com", "http://gl.example.com", ""} {
		saveSecret(t, st, integrations.CredGitLab)
		save(moved)
		if hasSecret(st, integrations.CredGitLab) {
			t.Fatalf("換到 %q 要刪權杖", moved)
		}
	}
	if !hasSecret(st, integrations.CredGitHub) {
		t.Fatal("GitHub 憑證不該動")
	}
}

// 瀏覽器授權的權杖綁定簽發的主機,換網址不刪(改回來照常)
func TestGitLabHostChangeKeepsOAuthCredential(t *testing.T) {
	svc, st, boss, _, _ := chainEnv(t)
	s := store.OrgSecret{Sealed: "sealed", OrgSecretMeta: store.OrgSecretMeta{Org: "o1", Kind: integrations.CredGitLab, Method: orgcreds.MethodOAuth, KeyID: "k"}}
	if err := st.SaveOrgSecret(s); err != nil {
		t.Fatal(err)
	}
	base := "https://gl.example.com"
	if _, err := svc.SaveGitLabSettings(boss, "o1", integrations.GitLabSettingsInput{BaseURL: &base}); err != nil {
		t.Fatal(err)
	}
	if !hasSecret(st, integrations.CredGitLab) {
		t.Fatal("瀏覽器授權不該刪")
	}
}

// 匯入把網址從 gitlab.com 改到自建站,一樣要刪
func TestGitLabImportDropsCredential(t *testing.T) {
	svc, st, boss, _, _ := chainEnv(t)
	saveSecret(t, st, integrations.CredGitLab)
	if _, err := svc.ImportGitLabSettings(boss, "o1", integrations.GitLabImport{BaseURL: "https://gl.example.com"}); err != nil {
		t.Fatal(err)
	}
	if hasSecret(st, integrations.CredGitLab) {
		t.Fatal("匯入換主機要刪權杖")
	}
}

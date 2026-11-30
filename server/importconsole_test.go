//go:build !omixor_minimal

package server

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omixor-core/config"
	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/store"
)

// import-console 指令:旗標檢查、-as 要是既有使用者、試跑不寫、實際匯入、GCP 照維運的允許清單。
// 各資料的對應與授權在 core/consoleimport/importer 的測試

func TestImportConsoleCommand(t *testing.T) {
	st, err := store.NewPG(testDB(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreateOrg(model.Org{ID: "o1", Name: "o1", CreatedAt: model.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveUser(model.User{ID: service.RandID("u_", 9), Email: "tim@example.com", Name: "Tim", Role: "admin", CreatedAt: model.Now()}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "orgs", "o1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "orgs", "o1", "gcp.json"), []byte(`{"project":"acme-prod-1","region":"asia-east1","services":["web"],"jobs":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.LoadFrom(func(k string) string {
		return map[string]string{"OMIXOR_GCP_PROJECTS": "o1=acme-prod-1"}[k]
	}, config.Server)
	run := func(args ...string) (int, string) {
		var out, errw bytes.Buffer
		code := RunImportConsoleCommand(context.Background(), args, cfg, st, &out, &errw)
		return code, out.String() + errw.String()
	}
	for _, args := range [][]string{
		{"-from-dir", dir},
		{"-as", "tim@example.com"},
		{"-as", "tim@example.com", "-from-db", "-from-dir", dir},
		{"-as", "tim@example.com", "-from-dir", dir, "extra"},
	} {
		if code, out := run(args...); code != 2 || !strings.Contains(out, "usage:") {
			t.Errorf("%v: code %d, %s", args, code, out)
		}
	}
	if code, out := run("-as", "nobody@example.com", "-from-dir", dir); code != 1 || !strings.Contains(out, "no user") {
		t.Errorf("unknown user: code %d, %s", code, out)
	}
	if code, out := run("-as", "tim@example.com", "-from-db"); code != 1 || !strings.Contains(out, "no old console data") {
		t.Errorf("empty source: code %d, %s", code, out)
	}
	code, out := run("-as", "tim@example.com", "-from-dir", dir, "-dry-run")
	if code != 0 || !strings.Contains(out, "DRY RUN") || !strings.Contains(out, "Would import: 1") {
		t.Errorf("dry run: code %d, %s", code, out)
	}
	if _, err := st.GetOrgDoc("o1", "gcp"); err == nil {
		t.Error("dry run saved settings")
	}
	code, out = run("-as", "tim@example.com", "-from-dir", dir)
	if code != 0 || !strings.Contains(out, "Imported: 1") {
		t.Errorf("import: code %d, %s", code, out)
	}
	if doc, err := st.GetOrgDoc("o1", "gcp"); err != nil || !strings.Contains(string(doc.Data), "acme-prod-1") {
		t.Errorf("gcp settings: %v %v", doc, err)
	}
}

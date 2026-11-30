package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteReadPermsAndAtomic(t *testing.T) {
	d := Dir{Root: filepath.Join(t.TempDir(), "r")}
	if err := d.Read("o1", "x.json", &map[string]any{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("不存在要回 ErrNotExist:%v", err)
	}
	if err := d.Write("o1", "agent-runner.json", map[string]any{"a": 1}); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d.Root, "orgs", "o1", "agent-runner.json")
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("檔案要 0600:%v %v", st, err)
	}
	if st, _ := os.Stat(filepath.Dir(p)); st.Mode().Perm() != 0o700 {
		t.Fatalf("資料夾要 0700:%o", st.Mode().Perm())
	}
	var got map[string]float64
	if err := d.Read("o1", "agent-runner.json", &got); err != nil || got["a"] != 1 {
		t.Fatalf("%v %v", got, err)
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Fatalf("不能留暫存檔:%v", ents)
	}
}

// 組織 id 與文件名稱不能跳出資料夾
func TestRejectsPathTraversal(t *testing.T) {
	d := Dir{Root: t.TempDir()}
	for _, org := range []string{"", "..", "../x", "a/b", ".hidden", "a b"} {
		if err := d.Write(org, "x.json", 1); err == nil {
			t.Errorf("組織 %q 要拒絕", org)
		}
	}
	for _, name := range []string{"", "../x.json", "a/b.json", ".x"} {
		if err := d.Write("o1", name, 1); err == nil {
			t.Errorf("文件 %q 要拒絕", name)
		}
	}
}

func TestSettingsRoundTripAndEnvRoot(t *testing.T) {
	t.Setenv("OMIXOR_RUNNER_DIR", filepath.Join(t.TempDir(), "env"))
	d, err := Open()
	if err != nil || filepath.Base(d.Root) != "env" {
		t.Fatalf("環境變數要覆寫:%v %v", d, err)
	}
	if s, err := d.LoadSettings(); err != nil || s != (Settings{}) {
		t.Fatalf("沒檔案是空的:%v %v", s, err)
	}
	want := Settings{Org: "acme", Server: "https://x.example"}
	if err := d.SaveSettings(want); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.LoadSettings(); got != want {
		t.Fatalf("%v", got)
	}
}

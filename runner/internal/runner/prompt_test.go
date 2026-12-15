package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omixor-core/model"
)

// 舊 server 不會把任務結果貼到 Issue:只有領取回應明示會貼,提示詞才叫角色不要自己留言
func TestSystemPromptFollowsServerCapability(t *testing.T) {
	const auto, manual = "系統會自動把 result 貼到該 Issue 的留言", "需要在 Issue 說明時,用 issue_update 留言。\n"
	for _, c := range []struct {
		autoPosts  bool
		want, none string
	}{{true, auto, manual}, {false, manual, auto}} {
		got := systemPrompt(model.Agent{ID: "eng", Name: "工程"}, Config{}, c.autoPosts)
		if !strings.Contains(got, c.want) || strings.Contains(got, c.none) || !strings.Contains(got, "5. 不要把任何憑證") {
			t.Errorf("autoPostsResult=%v:\n%s", c.autoPosts, got)
		}
	}
}

func TestDefaultProtectedDirs(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	t.Setenv("OMIXOR_CONFIG_DIR", "/cfg")
	if got := DefaultProtectedDirs(); len(got) != 2 || got[0] != "/cfg" {
		t.Fatalf("OMIXOR_CONFIG_DIR 要受保護:%v", got)
	}
	t.Setenv("OMIXOR_CONFIG_DIR", "")
	got := DefaultProtectedDirs("/data")
	if len(got) != 2 || got[0] != "/home/u/.config/omixor" || got[1] != "/data" {
		t.Fatalf("%v", got)
	}
}

// OMIXOR_CLAUDE_BIN 優先;不是可執行檔(沒有執行權限)就不採用
func TestLookClaudeBinEnvFirst(t *testing.T) {
	dir := t.TempDir()
	bin := dir + "/claude"
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMIXOR_CLAUDE_BIN", bin)
	if got := LookClaudeBin(); got != bin {
		t.Fatalf("要用環境變數指定的:%q", got)
	}
	if err := os.Chmod(bin, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LookClaudeBin(); got == bin {
		t.Fatal("沒有執行權限不能採用")
	}
}

// 受保護資料夾的檢查要解開符號連結,包住它或放在它裡面都不行
func TestNormalizeProtectedThroughSymlinks(t *testing.T) {
	root := t.TempDir()
	secret := filepath.Join(root, "home", "secret")
	project := filepath.Join(root, "project")
	for _, d := range []string{filepath.Join(secret, "sub"), project} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, name string) string {
		p := filepath.Join(root, name)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	toHome := link(filepath.Join(root, "home"), "to-home")
	toSecret := link(secret, "to-secret")
	protected := []string{secret, filepath.Join(root, "project-data-not-yet-created")}
	for _, bad := range []string{toHome, toSecret, secret, filepath.Join(secret, "sub"), filepath.Join(toHome, "secret", "sub")} {
		if _, err := Normalize(Config{Workdir: bad}, protected); err == nil {
			t.Errorf("要拒絕:%s", bad)
		}
	}
	// 受保護的清單本身是連結時也要擋
	if _, err := Normalize(Config{Workdir: secret}, []string{toSecret}); err == nil {
		t.Error("受保護資料夾是符號連結時要解開再比")
	}
	if c, err := Normalize(Config{Workdir: link(project, "to-project")}, protected); err != nil || c.Workdir != filepath.Join(root, "to-project") {
		t.Errorf("一般資料夾的連結可以用,存的仍是使用者給的路徑:%q %v", c.Workdir, err)
	}
}

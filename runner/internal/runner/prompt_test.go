package runner

import (
	"os"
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

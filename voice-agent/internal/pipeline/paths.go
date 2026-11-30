package pipeline

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// LiveRel shuttle 專案裡放腳本與 .voice.json 的資料夾(相對專案根目錄,用 / 分隔)
const LiveRel = "web/src/content/live"

var scriptRe = regexp.MustCompile(`^[A-Za-z0-9_./-]+\.voice\.json$`)

// ValidateScriptPath 工作的 script 欄位:只能是 web/src/content/live/ 底下的 *.voice.json 相對路徑(純文字檢查,不碰檔案系統)
func ValidateScriptPath(p string) error {
	if !scriptRe.MatchString(p) {
		return fmt.Errorf("script 路徑不合法:%q(只能是英數、底線、點、減號與 /,結尾 .voice.json)", p)
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, "//") {
		return fmt.Errorf("script 路徑不合法:%q", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." || part == "." || part == "" {
			return fmt.Errorf("script 路徑不能有 . 或 .. 段:%q", p)
		}
	}
	if !strings.HasPrefix(p, LiveRel+"/") {
		return fmt.Errorf("script 要在 %s/ 底下:%q", LiveRel, p)
	}
	return nil
}

// scriptTarget script(…/x.voice.json)對應 voice.mjs 的腳本參數:相對 live 資料夾的 x.json(同舊版送出的格式)
func scriptTarget(script string) string {
	return strings.TrimSuffix(strings.TrimPrefix(script, LiveRel+"/"), ".voice.json") + ".json"
}

// checkScriptFiles 用 os.Root 確認腳本本身存在、.voice.json 若存在也在專案內(符號連結跳出專案會被 os.Root 拒絕)
func checkScriptFiles(root *os.Root, script string) error {
	src := LiveRel + "/" + scriptTarget(script)
	st, err := root.Stat(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("找不到腳本 %s", src)
		}
		return fmt.Errorf("腳本 %s 不能用:%v", src, err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("腳本 %s 不是一般檔案", src)
	}
	if _, err := root.Stat(script); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("script %s 不能用:%v", script, err)
	}
	return nil
}

// Shuttle 通過驗證的 shuttle 專案位置
type Shuttle struct {
	Root    string // 解開符號連結後的絕對路徑
	WorkDir string // 執行 npm 的資料夾:有 web/package.json 就用 web/(同舊版),否則專案根目錄
}

// ValidateShuttle 檢查旁白專案路徑:絕對路徑、是資料夾、有 package.json(根目錄或 web/)與 web/src/content/live,
// 且不能是 protected(omixor 的設定與憑證資料夾、代理自己的資料夾)、不能包住也不能在它們裡面,
// 不能是家目錄本身或家目錄底下的點開頭資料夾(~/.ssh、~/.config 之類)。
func ValidateShuttle(path string, protected []string) (Shuttle, error) {
	var zero Shuttle
	if path == "" {
		return zero, errors.New("還沒設定旁白專案路徑:omixor-voice-agent config shuttle <路徑>")
	}
	if !filepath.IsAbs(path) {
		return zero, fmt.Errorf("旁白專案路徑要是絕對路徑:%q", path)
	}
	root, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return zero, fmt.Errorf("旁白專案路徑不能用:%v", err)
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return zero, fmt.Errorf("旁白專案路徑不是資料夾:%q", path)
	}
	if err := refuseProtected(root, protected); err != nil {
		return zero, err
	}
	sh := Shuttle{Root: root}
	switch {
	case isFile(filepath.Join(root, "web", "package.json")):
		sh.WorkDir = filepath.Join(root, "web")
	case isFile(filepath.Join(root, "package.json")):
		sh.WorkDir = root
	default:
		return zero, fmt.Errorf("%s 底下找不到 package.json(根目錄或 web/)", root)
	}
	if st, err := os.Stat(filepath.Join(root, filepath.FromSlash(LiveRel))); err != nil || !st.IsDir() {
		return zero, fmt.Errorf("%s 底下找不到 %s(不像 shuttle 專案)", root, LiveRel)
	}
	return sh, nil
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func within(base, p string) bool {
	rel, err := filepath.Rel(base, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func refuseProtected(root string, protected []string) error {
	if root == filepath.Dir(root) {
		return errors.New("旁白專案路徑不能是根目錄")
	}
	for _, p := range protected {
		if p == "" {
			continue
		}
		real := p
		if r, err := filepath.EvalSymlinks(p); err == nil { // 資料夾還不存在時用原路徑比
			real = r
		}
		if within(real, root) || within(root, real) {
			return fmt.Errorf("旁白專案路徑不能包住或位在 %s 裡面(那裡有登入資料或代理的資料)", p)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if h, err := filepath.EvalSymlinks(home); err == nil {
			home = h
		}
		if root == home {
			return errors.New("旁白專案路徑不能是家目錄本身")
		}
		if within(home, root) {
			rel, _ := filepath.Rel(home, root)
			if strings.HasPrefix(strings.Split(rel, string(filepath.Separator))[0], ".") {
				return fmt.Errorf("旁白專案路徑不能放在家目錄的隱藏資料夾裡:%s", root)
			}
		}
	}
	return nil
}

// DefaultProtectedDirs omixor 的設定與憑證資料夾(~/.config/omixor、OMIXOR_CONFIG_DIR)加上額外的(代理自己的資料夾)
func DefaultProtectedDirs(extra ...string) []string {
	var out []string
	if d := os.Getenv("OMIXOR_CONFIG_DIR"); d != "" {
		out = append(out, d)
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".config", "omixor"))
	}
	if base, err := os.UserConfigDir(); err == nil {
		out = append(out, filepath.Join(base, "omixor"))
	}
	return append(out, extra...)
}

// Package store 是 omixor-runner 在本機存的資料:設定、執行日誌、狀態。全部在 runner 自己的資料夾,不存進 server。
//
//	<資料夾>/settings.json           要連哪個 server、照看哪個組織(config org)
//	<資料夾>/orgs/<組織>/agent-runner.json、agent-run-logs.json   每個組織的角色設定與執行日誌(runner.Store)
//	<資料夾>/state.json              正在跑的 runner 程序的狀態(pid、目前這筆),給 status、stop 用
//
// 資料夾預設是使用者設定資料夾下的 omixor-runner(macOS ~/Library/Application Support、Linux $XDG_CONFIG_HOME 或 ~/.config),
// 環境變數 OMIXOR_RUNNER_DIR 可覆寫。資料夾權限 0700、檔案 0600(設定裡有工作資料夾路徑,日誌有任務內容);寫入是原子的(暫存檔再改名)。
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"omixor-core/fsutil"
)

// Dir 資料夾;實作 runner.Store
type Dir struct{ Root string }

// DefaultRoot OMIXOR_RUNNER_DIR > 使用者設定資料夾/omixor-runner
func DefaultRoot() (string, error) {
	if d := os.Getenv("OMIXOR_RUNNER_DIR"); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("找不到使用者設定資料夾,請設定 OMIXOR_RUNNER_DIR:%v", err)
	}
	return filepath.Join(base, "omixor-runner"), nil
}

// Open 開啟預設資料夾
func Open() (Dir, error) {
	r, err := DefaultRoot()
	return Dir{Root: r}, err
}

var orgRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// 組織 id 與文件名稱來自 server 或指令列,進路徑前一律檢查(不能跳出資料夾)
func (d Dir) orgPath(org, name string) (string, error) {
	if !orgRe.MatchString(org) || org == ".." {
		return "", fmt.Errorf("組織 id 不合法:%q", org)
	}
	if name == "" || name != filepath.Base(name) || name[0] == '.' {
		return "", fmt.Errorf("文件名稱不合法:%q", name)
	}
	return filepath.Join(d.Root, "orgs", org, name), nil
}

// Read 讀某組織的文件;不存在回 fs.ErrNotExist
func (d Dir) Read(org, name string, v any) error {
	p, err := d.orgPath(org, name)
	if err != nil {
		return err
	}
	return ReadJSON(p, v)
}

// Write 寫某組織的文件
func (d Dir) Write(org, name string, v any) error {
	p, err := d.orgPath(org, name)
	if err != nil {
		return err
	}
	return WriteJSON(p, v)
}

// Path 資料夾內的檔案路徑(settings.json、state.json)
func (d Dir) Path(name string) string { return filepath.Join(d.Root, name) }

// ReadJSON 讀並解析;不存在回 fs.ErrNotExist
func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// WriteJSON 原子寫入(0600,上層資料夾 0700)
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(b, '\n'), fsutil.Opts{})
}

// Settings runner 自己的設定(不是角色設定):連哪個 server、照看哪個組織、角色端點(預設是 server 網址 + /mcp/agent)
type Settings struct {
	Endpoint string `json:"endpoint,omitempty"`
	Org      string `json:"org,omitempty"`
	Server   string `json:"server,omitempty"`
	// RemoteStart 允許網頁讓這台開始執行(預設關;只能在本機改:config remote on|off)
	RemoteStart bool `json:"remoteStart,omitempty"`
	// LogUploadOff 不把執行日誌送給 server(預設 false = 照常送;只能在本機改:config logs on|off)
	LogUploadOff bool `json:"logUploadOff,omitempty"`
	// RunnerID 回報給 server 時的身分(第一次回報時產生)
	RunnerID string `json:"runnerId,omitempty"`
}

// LoadSettings 沒有檔案是空的
func (d Dir) LoadSettings() (Settings, error) {
	var s Settings
	if err := ReadJSON(d.Path("settings.json"), &s); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Settings{}, err
	}
	return s, nil
}

// SaveSettings 存設定
func (d Dir) SaveSettings(s Settings) error { return WriteJSON(d.Path("settings.json"), s) }

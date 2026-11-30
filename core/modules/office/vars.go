package office

import (
	"sync/atomic"

	"omixor-core/config"
)

// 維運設定的環境變數由模組自己登記(config.Register,package init);文件由 core/docsgen 在 blank import 本套件後產生。
// (原本是 core/config 的內建設定 OMIXOR_OFFICE_DIR,程式只有已移除的 console;搬到外掛,名稱不變。)
var officeDirVar = config.Register(&config.Var{Name: "OMIXOR_OFFICE_DIR", Kind: config.Path, Group: config.GroupLocal, Programs: []config.Program{config.Local},
	DefaultDoc: "<執行檔>/../../office3d、<執行檔>/../office3d、<執行檔>/office3d、<工作目錄>/office3d、<工作目錄>/../office3d",
	Doc: "3D 辦公室(office3d)資料夾,裡面要有 places.json;辦公室外掛從這裡讀角色與地點,並在 /api/orgs/{org}/office/files/ 提供檢視器與 glb 模型" +
		"(只開放白名單內的檔案,不會讀到資料夾外面)。設了但裡面沒有 places.json 時不會改找別的位置:辦公室顯示為不可用,伺服器照常啟動"})

// dirSetting Configure 讀到的 OMIXOR_OFFICE_DIR(沒呼叫 Configure,例如測試,就是空字串 = 用預設位置)
var dirSetting atomic.Value // string

func configuredDir() string {
	s, _ := dirSetting.Load().(string)
	return s
}

// configure 啟動時讀 OMIXOR_OFFICE_DIR。資料夾不存在不算設定錯誤(辦公室只是不可用,見 ResolveDir),所以不回錯誤
func configure(cfg *config.Config) error {
	dirSetting.Store(cfg.Str(officeDirVar))
	return nil
}

package voice

import "omixor-core/config"

// 維運設定的環境變數由模組自己登記(config.Register,package init);文件由 core/docsgen 在 blank import 本套件後產生。
var (
	allowedHostsVar = config.Register(&config.Var{Name: "OMIXOR_VOICE_ALLOWED_HOSTS", Kind: config.String, Group: config.GroupServer, Programs: []config.Program{config.Server},
		DefaultDoc: "沒有(旁白發佈只能連公開位址)",
		Doc: "旁白發佈(把審核過的 .voice.json 寫到網站後台 /api/admin/scripts 並讀回比對)允許連到「解析成內網位址」的主機名稱(逗號分隔,只寫主機名稱,不含 https:// 與連接埠,例如 site.corp.example.com)。" +
			"對外連線預設只能連公開位址(防 SSRF);網站在內網時要列在這裡。只放行名稱,不放行整段網段;組織管理員設定的網址若不在這份清單內,仍然只能連公開位址。" +
			"格式不對(帶 scheme、連接埠、路徑或空白)時伺服器拒絕啟動"})
	caFileVar = config.Register(&config.Var{Name: "OMIXOR_VOICE_CA_FILE", Kind: config.Path, Group: config.GroupServer, Programs: []config.Program{config.Server},
		Doc: "網站用內部 CA 簽發憑證時,旁白發佈信任的 CA 憑證檔(PEM;加在系統信任清單之外,沒有「略過憑證驗證」的選項)。檔案不存在或不是 PEM 時伺服器拒絕啟動"})
)

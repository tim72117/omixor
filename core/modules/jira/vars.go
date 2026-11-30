package jira

import "omixor-core/config"

// 維運設定的環境變數由模組自己登記(config.Register,package init);文件由 core/docsgen 在 blank import 本套件後產生。
var (
	allowedHostsVar = config.Register(&config.Var{Name: "OMIXOR_JIRA_ALLOWED_HOSTS", Kind: config.String, Group: config.GroupServer, Programs: []config.Program{config.Server},
		DefaultDoc: "沒有(Jira 只能連解析到公開位址的主機)",
		Doc: "Jira 外掛允許連到「解析成內網位址」的主機名稱(逗號分隔,只寫主機名稱,不含 https:// 與連接埠,例如 jira.corp.example.com)。" +
			"Jira 對外連線預設只能連公開位址(防 SSRF);自建 Jira(Data Center)在內網時要列在這裡。只放行名稱,不放行整段網段;" +
			"組織管理員設定的 Jira 網址主機若不在這份清單內,仍然只能連公開位址。項目帶 scheme、路徑、連接埠或空白時伺服器拒絕啟動"})
	caFileVar = config.Register(&config.Var{Name: "OMIXOR_JIRA_CA_FILE", Kind: config.Path, Group: config.GroupServer, Programs: []config.Program{config.Server},
		Doc: "自建 Jira 用內部 CA 簽發憑證時,Jira 外掛(驗證憑證、讀 Issue 與附件)信任的 CA 憑證檔(PEM;加在系統信任清單之外,沒有「略過憑證驗證」的選項)。" +
			"檔案不存在或不是 PEM 時伺服器拒絕啟動"})
)

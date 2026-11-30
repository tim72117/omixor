package integrations

import "omixor-core/config"

// 維運設定的環境變數由模組自己登記(config.Register,package init);文件由 core/docsgen 在 blank import 本套件後產生。
var (
	gcpProjectsVar = config.Register(&config.Var{Name: "OMIXOR_GCP_PROJECTS", Kind: config.String, Group: config.GroupServer, Programs: []config.Program{config.Server},
		DefaultDoc: "沒有(沒有任何組織可以用伺服器的 Cloud Run 身分讀 GCP)",
		Doc: "組織可以用「伺服器的 Cloud Run 執行身分(ADC)」讀哪些 GCP 專案的允許清單(Cloud Run、日誌、監控,唯讀)。" +
			"執行身分是整台伺服器共用的,所以由維運者決定每個組織能讀哪些專案。格式:組織=專案1,專案2;組織=專案3(組織與專案用 = 隔開,專案之間逗號,組織之間分號;" +
			"例如 acme=acme-prod,acme-stg;beta=beta-prod)。空白會忽略;格式不對(缺 =、專案 id 不合格、組織重複)時伺服器拒絕啟動。" +
			"組織管理員只能從清單裡選專案。組織自己設了 GCP 服務帳戶金鑰(組織整合憑證)時不看這份清單,改用該金鑰本身的權限"})
	allowedHostsVar = config.Register(&config.Var{Name: "OMIXOR_INTEGRATION_ALLOWED_HOSTS", Kind: config.String, Group: config.GroupServer, Programs: []config.Program{config.Server},
		DefaultDoc: "沒有(只有 OMIXOR_GITLAB_URL 的主機例外)",
		Doc: "整合(目前是自建 GitLab 的唯讀讀取與憑證驗證)允許連到「解析成內網位址」的主機名稱(逗號分隔,只寫主機名稱,不含 http:// 與連接埠,例如 gitlab.corp.example.com)。" +
			"整合對外連線預設只能連公開位址(防 SSRF);自建 GitLab 在內網時要列在這裡。OMIXOR_GITLAB_URL 的主機自動算在內,不用重複寫。" +
			"只放行名稱,不放行整段網段;組織管理員設定的 GitLab 網址若不在這份清單內,仍然只能連公開位址"})
	gitLabCAFileVar = config.Register(&config.Var{Name: "OMIXOR_GITLAB_CA_FILE", Kind: config.Path, Group: config.GroupServer, Programs: []config.Program{config.Server},
		Doc: "自建 GitLab 用內部 CA 簽發憑證時,整合(讀 MR、Pipeline 與驗證 token)信任的 CA 憑證檔(PEM;加在系統信任清單之外,沒有「略過憑證驗證」的選項)。" +
			"檔案不存在或不是 PEM 時伺服器拒絕啟動。和 OMIXOR_GITLAB_CA_CERT(GitLab 登入用)各自獨立,同一個 CA 兩個都要設"})
)

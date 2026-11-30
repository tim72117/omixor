// Package voice 是選用模組「旁白發佈」(畫面:CI/CD › 旁白發佈):旁白語音批次的雲端那一半 —— 工作佇列、試聽與審核、發佈到網站、MCP 工具。
//
// 產生旁白(npm run voice 呼叫 Gemini Batch、轉 mp3、上傳 GCS)要在使用者本機的旁白專案(shuttle)跑,雲端伺服器做不到,
// 所以由另一支本機程式 voice-agent 領工作來做,做完把改動的 .voice.json 與新音檔的網址回報給這個模組;
// 這個模組只負責:誰送了什麼工作、現在做到哪、審核畫面(diff 與試聽)、人按發佈時把檔案寫到網站並讀回比對。
//
// 取代的舊 console 檔案(只存在 git 歷史,可用 git log / git show 取得):console/internal/core/voice*.go、console/internal/mcp/tools_voice.go 與相關畫面接線
//
// 憑證種類:voice(登記在 core/orgcreds,方法 bearer = 網站後台的管理員 API token,只用來發佈;設定憑證前要先設網址,存之前會向網站驗證一次)
//
// 工作狀態:queued → running → review → published;cancelled(排隊中、執行中、待審核都可以取消)、failed(可以重試回到 queued)。
// 已結束的(published、cancelled、failed)可以從清單移除。
// 資料表:omixor_voice_jobs(遷移見 store.go;表名前綴 omixor_voice_)。
//
// 內容:
//
//	module.go    註冊(功能、遷移、API 路由、MCP 工具、網頁介面)
//	vars.go      維運設定的環境變數(OMIXOR_VOICE_ALLOWED_HOSTS、OMIXOR_VOICE_CA_FILE);config.go 讀取與檢查、對外 client
//	settings.go  組織設定(網址、試聽 bucket、是不是正式站;存在 OrgDoc,kind = voice);kinds.go 憑證種類與驗證
//	model.go     工作與回報的資料格式、輸入檢查;store.go 資料表與 SQL;diff.go 審核用的 unified diff
//	jobs.go      送出、清單、詳情、取消、重試、移除;agent.go 代理協定(next、report);publish.go 發佈
//	site.go      對網站後台的 PUT / GET(發佈與讀回比對)
//	routes.go    REST 路由與協定文件;web.go 開放給瀏覽器的路由與畫面能力;tools.go MCP 工具
//
// 安全邊界:
//
//	發佈:只有網頁登入的組織管理員能發佈(web 層要求 confirm: true、群組限頻 voice-publish、稽核 web.publish);
//	      omx_ token(代理、CLI)、OAuth、角色憑證都不行,MCP 沒有發佈工具(也不該有)
//	代理路由:只收 omx_ 使用者 token 且是組織成員;不在網頁白名單裡(瀏覽器碰不到)
//	試聽:result.audio 的網址只收 https://storage.googleapis.com/ 的物件;畫面的 CSP media-src 只開放這個主機
//
// 加上與拆除:
//
//	加上:入口程式的 modules.go 加一行 `_ "omixor-core/modules/voice"`(發行組合見 server/cmd/*/modules.go)
//	拆除:刪掉那一行 import、`core/modules/voice/` 與 `web/src/modules/voice/`;重編即可。
//	      資料(工作表)與憑證留在資料庫,不會被動到;要清掉:omixor-server modules purge voice --confirm
//	      (組織存著的功能開關值保留但不生效,見 core/model/features.go)
package voice

import (
	"omixor-core/model"
	"omixor-core/module"
)

// ModuleID 模組代號
const ModuleID = "voice"

// featureVoice 模組的功能開關(MCP 工具與 service 共用)
const featureVoice = "pipelines.voice"

// Features 模組擁有的功能(從 core/model/features.go 搬來,key、預設值不變):組織層預設關(需要另外設定旁白專案與發佈連線)
var Features = []model.Feature{
	{Key: featureVoice, Parent: "pipelines", Name: "旁白發佈", Description: "旁白語音批次(試聽後發佈;需另外設定旁白專案與發佈連線)", Default: false},
}

func init() {
	module.Register(module.Module{
		ID:            ModuleID,
		Name:          "旁白發佈",
		Description:   "Narration voice batches: a job queue for a local generation agent, audition and review, publishing to the website, and MCP tools (publishing is web-UI only).",
		Features:      Features,
		Configure:     configure,
		Routes:        routes,
		Tools:         moduleTools(),
		Web:           webSurface(),
		ImportConsole: importConsole,
		Migrations: []module.Migration{
			{Version: 1, Name: "jobs", SQL: migrationJobs, Tables: []string{"omixor_voice_jobs"}},
		},
	})
}

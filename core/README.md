# omixor-core

omixor 的核心後端模組(Go)。目前有:

| 套件 | 內容 |
|---|---|
| `model` | 共用的資料型別(Issue、組織、成員、使用者、token、操作紀錄、虛擬角色、文件櫃、組織鏈、訊息頻道),JSON 格式和 app、omixor-web 相同 |
| `store` | 存放介面,正式實作是 PostgreSQL(`store.NewPG`);測試一律用 PostgreSQL(`storetest.New(t)`,見 `storetest/storetest.go` 檔頭說明) |
| `service` | 商業邏輯與權限:授權(用 evoleap 證明身分,發 omixor 自己的 token)、組織與成員、Issue、虛擬角色與任務、文件櫃、組織鏈、訊息頻道 |
| `api` | HTTP 路由(`api.New(svc).Handler()`) |
| `client` | 連線上 omixor server 的用戶端,提供和 `service` 一樣的 Issue/組織操作 |
| `secretbox` | 加密存進資料庫的機密(標準函式庫的 AES-256-GCM);v2 格式把密文綁在用途上(`SealWith`/`OpenWith` 的 context,例如組織與憑證種類),沒有金鑰時不退回明文;金鑰環支援輪替(`OMIXOR_SECRET_KEY`、`OMIXOR_SECRET_KEYS_OLD`) |
| `openurl` | 用系統預設瀏覽器開網址的指令(omixor CLI、omixor-mcp、console、evoleap 登入共用) |
| `modules/integrations` | 選用模組:組織的 GitHub、GitLab 設定、整合憑證(加密存放、write-only)、GitHub、GitLab、GCP 唯讀讀取器與 MCP 工具(見下面「選用模組」) |
| (已移到 `../server`) | 線上服務 omixor-server(Cloud Run),引用本模組 |
| `cmd/omixor` | 管理 CLI |
| (獨立軟體 `../runner`) | 角色自動執行 omixor-runner:用使用者 token 連 server 的 REST 領任務、啟動本機 `claude -p`、回報;引用本模組的 `client`、`claude`、`cli`(登入),見 `../runner/README.md` |
| (獨立軟體 `../voice-agent`) | 旁白生成代理 omixor-voice-agent:用使用者 token 連旁白外掛的代理路由(`/api/orgs/{org}/integrations/voice/agent/…`)領工作、在本機跑 shuttle 的 `npm run voice`、上傳結果;引用本模組的 `client`、`cli`(登入)、`fsutil`,見 `../voice-agent/README.md` |

## 架構

- **核心**(本模組):授權、組織、Issue 等後端模組。
- **omixor-web(舊 console)已移除**:併進 `../server`;舊的原始碼只在 git 歷史裡(`git show HEAD:console/…`、`git log -- console`)。
- **server**(`../server`):線上服務 omixor-server;設了 `OMIXOR_UI_DIR` 與 `OMIXOR_PUBLIC_URL` 時在 `/console/` 提供同一套操作畫面(`../web`),瀏覽器登入與 cookie 的限制在 `server/webauth.go`,見 `../server/README.md`。
- **mac**(macOS App,Swift):介面殼層與資料快取,重要資料從 omixor server 取得。

## 選用模組

有些功能做成選用模組(做法一:編譯時決定,同 Caddy 的 xcaddy、CoreDNS 的 plugin.cfg):模組是獨立的 Go 套件(`modules/…`),
在 `init()` 呼叫 `module.Register`(`module/module.go`)登記自己的功能(`model.RegisterFeature`)與 API 路由;
存資料用 store 的通用組織設定文件(`GetOrgDoc` / `SaveOrgDoc`)。核心本身不 import 任何模組,
由入口程式用 `import _ "omixor-core/modules/…"` 決定要不要編進去(各 cmd 的 `modules.go`;`-tags omixor_minimal` 只有核心)。
沒編進來的模組:路由 404、功能不出現在 `/api/system/features` 與 `/api/orgs/{org}/system`;`GET /api/modules` 列出編進來的模組。

- `modules/integrations`:程式碼倉庫(組織的 GitHub、GitLab 設定,`/api/orgs/{org}/integrations/github|gitlab`,功能 `development.repos`,開發進度 › Repositories),加上整合憑證(加密存放)與 GitHub、GitLab、GCP 的唯讀資料(路由清單見 `modules/integrations/module.go`)

## plugin 開發與拆除

外掛(`core/modules/<id>/`)是編譯時決定的:入口程式的 `modules.go`(`server/cmd/omixor-server`、`server/cmd/omixor-local`)一行 `import _` 就編進去,拿掉就不在執行檔裡。
目前的外掛:integrations、jira、visitors、voice、facebook(都在 server 與 local)、office(單行程,只在 local):

- `modules/jira`:把 Jira 專案的 Issue(含留言與圖片附件)匯入組織的 Issue,只讀 Jira。憑證種類 `jira`(basic = email:API token、pat);MCP 工具 `jira_projects`、`jira_import`;REST 在 `/api/orgs/{org}/integrations/jira/*`,畫面是開發進度 › Jira(功能 `development.jira`)
- `modules/visitors`:讀網站後台的會員與訪客統計(懶讀、快取與節流用 `core/snapcache`,限流與出錯時回舊資料)。憑證種類 `visitors`(bearer = 管理員 token);MCP 工具 `site_visitors`;畫面是監控 › 網站訪客(功能 `monitoring.visitors`)
- `modules/voice`:旁白發佈的雲端一半。組織管理員派工作,本機代理(`../voice-agent`,用 omx_ token)領取、產生、回報;人在畫面上看差異、試聽,**只有網頁登入的組織管理員**能發佈到網站。憑證種類 `voice`(bearer = 網站管理員 token);MCP 工具 `voice_jobs`、`voice_submit`(沒有發佈工具);REST 在 `/api/orgs/{org}/integrations/voice/*`,畫面是 CI/CD › 旁白發佈(功能 `pipelines.voice`)
- `modules/facebook`:Facebook 粉絲專頁的貼文、成效、排程貼文與草稿(Graph API,主機固定 graph.facebook.com)。發佈、排程、取消排程**只有網頁登入的組織管理員**能做且要 `confirm:true`(同旁白發佈,`service.RequireWebPublisher`;omx_ token 含管理員、OAuth、角色一律 403)。憑證種類 `facebook`(page_tokens = JSON `{"pages":[{"id","token"}]}`)與 `facebook_app`(Meta 應用程式);專頁權杖可貼上或由網頁登入的組織管理員用 Meta 登入取得(回呼 `/api/integrations/facebook/oauth/callback`,設定步驟見 [server/README](../server/README.md#粉絲專頁使用-meta-登入));MCP 工具 `fb_pages`、`fb_posts`、`fb_insights`、`fb_drafts`、`fb_draft_save`(沒有發佈工具);REST 在 `/api/orgs/{org}/integrations/facebook/*`,畫面是 AI 自動化 › 粉絲專頁(功能 `automation.facebook`)
- `modules/office`:3D 虛擬辦公室(`office3d/`)的後端橋接,狀態只在記憶體、每個組織一個 Hub。不需要憑證;MCP 工具 `office_move`、`office_state`;REST 在 `/api/orgs/{org}/office/*`;單行程,只掛在 omixor-local

各外掛的維運環境變數(`OMIXOR_JIRA_*`、`OMIXOR_VISITORS_*`、`OMIXOR_VOICE_*`、`OMIXOR_OFFICE_DIR`;facebook 沒有)見 [docs/configuration.md](../docs/configuration.md)。

**加上**:建 `core/modules/<id>/`,在 `init()` 呼叫 `module.Register(module.Module{ID, Features, Routes, Tools, Migrations, Web, ...})`;
憑證種類用 `orgcreds.RegisterKind`、維運設定用 `config.Register`(後者要把套件加進 `core/docsgen/imports.go`);前端放 `web/src/modules/<id>/index.ts`;最後在 `modules.go` 加 import。

**拆除**:刪掉 `modules.go` 的 import 那一行、`core/modules/<id>/` 與 `web/src/modules/<id>/`,重編即可。
資料表與憑證留在資料庫、不會被動到;組織存著的功能開關值保留但不生效;要清掉資料用 `omixor-server modules purge <id> --confirm`(列表用 `modules list`)。
再加回去時資料原樣回來。

**舊 console 資料**:`core/consoleimport` 把併入前的 console 存下的資料匯入(`omixor-server import-console`,對照表與用法見 `server/README.md`)。模組自己的資料由模組實作 `module.Module.ImportConsole`(`import_console.go`),SQL 與檢查留在模組內;沒編進來的模組,它的舊檔案只列在報告。

**驗收清單(測試強制)**:
- 預設組合的 `GET /api/modules` 列出該有的外掛與功能 key,最小組合(`-tags omixor_minimal`)一個都沒有(`server/plugin_matrix_*_test.go`、`TestWebMinimal`)
- 兩個發行組合的 import 清單固定,雲端 server 不含 office(`TestDistributionPluginLists`);雲端拒絕單行程外掛、本機放行(`core/modules/catalog_test.go`)
- 搬出核心的功能 key(pipelines.voice、monitoring.visitors、automation.facebook)由外掛擁有、定義不變(`TestMovedFeatureKeysUnchanged`);外掛不在時存著的值保留、不出現在清單、不能直接改(`TestStoredPluginFeatureKeysKeptAndIgnored`)
- 外掛拿掉:遷移的表與憑證列還在、API 不列也不收、金鑰輪替照樣處理、重開機成功、再加回來原樣(`TestPluginRemovalKeepsCredentialRows`、`TestModuleDetachedAndPurge`)

## 權限

- 伺服器管理員(`users.role = admin`):管使用者、token、操作紀錄,建立組織,看得到所有組織
- 組織管理員(`org_members.role = admin`):管自己組織的成員
- 組織成員:讀寫自己組織的 Issue 與文件櫃的文件;作者一律是自己(不能冒名)
- 文件櫃的結構(區塊與頁籤):組織管理員
- 角色身分(角色憑證):文件櫃只能讀寫角色 `docAccess` 範圍內的位置,署名是角色;不能刪文件、不能改結構
- 訊息頻道:組織成員建頻道、看自己是成員的頻道,組織管理員看全部;角色身分只能看與發自己是成員的頻道(見下方「訊息頻道」)

## 組織

組織的所有資訊都存在核心(`omixor_orgs`):`id`(建立後不能改)、`name`、`symbol`(圖示名稱)、`color`(顏色)、`note`(備註)、`createdAt`;列出「我的組織」時另外帶 `myRole`。圖示、顏色、備註沒設是空字串,怎麼顯示由介面決定。

- `POST /api/orgs`:`{id, name, symbol?, color?, note?}` 建立(伺服器管理員)
- `POST /api/orgs/{org}/delete`:刪除組織與全部資料(伺服器管理員);CLI 是 `omixor orgs delete <id> [--confirm <id>]`
- `PUT /api/orgs/{org}`:`{name, symbol?, color?, note?}` 修改(伺服器管理員;name 不能空白)
- 刪除組織只有 `service.DeleteOrg`(連成員與 Issue 一起刪,不能復原),沒有 HTTP 路由

舊的 PostgreSQL 資料庫啟動時會自動補上 `symbol`、`color`、`note` 三欄(`alter table … add column if not exists`)。

## Issue 的所屬倉庫(repo)

Issue 可以標記它屬於哪個程式碼倉庫:`repo` 欄位(`model.Issue.Repo`,JSON `repo`,未標記時不出現)。一張 Issue 一個倉庫。

- 格式:`owner/name`(GitHub)或 `group/sub/project`(GitLab),可在前面加平台前綴 `github:`、`gitlab:`;空字串 = 未標記
- 驗證(`model.CleanRepo`):去頭尾空白;只允許英數與 `-` `_` `.` `/` `:`,最長 200;不合格 400(建立、修改、匯入都檢查)
- 建立 `{…, repo?}`;修改 `{repo?}`:有給才改,`""` 清除
- 篩選:`GET /api/orgs/{org}/issues?repo=<repo>`、MCP `issues` 的 `repo` 參數(`service.FilterIssuesByRepo`;不分大小寫,`github:`/`gitlab:` 前綴有一邊沒寫就忽略前綴比較)
- PostgreSQL:`omixor_issues.repo text not null default ''`(舊資料庫啟動時自動補欄位)

## 文件櫃

Markdown 文件依區塊與頁籤分類(同 app 的 Cabinet)。一個組織一份結構與一份文件清單,存在 `omixor_cabinet_layouts`(org → layout jsonb)與 `omixor_docs`(主鍵 (org, id),id 是 `DOC-<n>`,`pos` 大的在前)。刪除組織一併刪。

- 結構:區塊 `{id, label, path, tabs}`,頁籤 `{path(用 / 開頭,當 id), label, code?, group?}`;組織沒存過結構時是空白結構(總覽、文件),`layoutSaved: false`
- 改結構前檢查(`model.ValidateCabinetLayout`):名稱不空、id 不重複、頁籤用 `/` 開頭、被拿掉的區塊或頁籤裡不能還有文件
- 存文件前依範本檢查(`model.ValidateDocBody`):內文開頭 `---` 欄位的 `kind` 有對應範本(`kind: template`、`for: <kind>`、`required: …`,內含 ```` ```html ```` 版面)時,必填欄位要有;範本本身要有 `for` 與 html 區塊
- 顯示用的整頁 HTML 不在核心:介面用核心給的文件與範本自己產生(web 的 `src/lib/docPage.ts`、app 的 `DocTemplates.page`,共用 repo 的 `templates/doc/docrender.js`)
- 角色的 `docAccess`:key 是區塊 id 或頁籤網址,值 `read`/`write`(頁籤的設定優先於區塊);`agent_upsert` 的 `doc_access` key 也可以給區塊名稱、頁籤名稱或代號,核心依結構換成 id

API:

- `GET /api/orgs/{org}/cabinet`:`{layout, docs, layoutSaved}`(角色憑證只看到能讀的文件)
- `POST /api/orgs/{org}/cabinet/layout`:`{layout}` 改結構(組織管理員)
- `POST /api/orgs/{org}/cabinet/import`:`{layout?, docs?}` 第一次搬資料用(組織管理員;已經有文件就 409,已經有結構就略過結構)
- `GET /api/orgs/{org}/docs`、`GET /api/orgs/{org}/docs/{id}`(id 不分大小寫;回應多帶 `version` 內文版本,`POST /docs/{id}` 的回應也有)
- `POST /api/orgs/{org}/docs`:`{title, body, section, tab?, tags, author?}` 新增(`author` 只有伺服器管理員給的算數)
- `POST /api/orgs/{org}/docs/{id}`:`{title?, body?, appendBody?, section?, tab?, tags?, baseVersion?}` 修改;給 `section` 就是搬移;整份覆寫 `body` 帶 `baseVersion` 時版本不符回 409
- `POST /api/orgs/{org}/docs/{id}/delete`(成員;角色憑證不行)
- `GET /api/orgs/{org}/docs/{id}/template`:`{template: {docId, html, css} | null}` 顯示用的範本(權限同讀文件;只找文件所在專案與未分專案的)
- `POST /api/orgs/{org}/docs/{id}/read`:分段讀(像讀真實檔案,省 agent 的上下文):`{outline}` 大綱(各段 id、標題、行號範圍、字數)、`{section}` 讀一段(id 或標題)、`{from, to}` 讀行號範圍、`{grep, context}` 搜尋;都會回 `version`(內文雜湊)
- `POST /api/orgs/{org}/docs/{id}/edit`:局部修改(三種擇一):`{edits: [{old, new, all?}]}` 字串取代(old 必須唯一,任何一個失敗都不改)、`{replaceSection, content}` 整段替換(保留標題)、`{appendToSection, content}` 接在段尾(content 自帶標題就是插入新段落);帶 `baseVersion` 時版本不符:字串取代在最新內文上再套一次,其他回 409。只回改到的那幾行與新版本。權限、範本必填欄位同一般修改。段落規則見 `model/docsections.go`
- MCP:`docs` 給 id 時可帶 `outline`、`part`、`from`/`to`、`grep`/`context`、`full`(超過 6000 字的文件只給 id 時只回大綱與開頭);`doc_save` 可帶 `edits`、`replace_part`、`append_to_part` + `content`、`base_version`(整份覆寫 `body` 帶 `base_version` 時版本不符回 409;REST 的 `POST /docs/{id}` 是 `baseVersion`)
- MCP:`cabinet_layout_save`(管理端點,組織管理員)改文件櫃結構:`add_sections`([{label, id?}],id 自動編 s<n>)、`add_tabs`([{section, label, code?, group?, path?}],path 自動編 /<區塊 id>/<n>)、`update`(改名)、`remove`;一次存檔,移除的位置還有文件就整批拒絕

## 組織鏈

資訊流動方向:CEO 給研發長「目標」,研發長給產品經理、設計師、工程師「任務」,做完的人回報給派工的人。一個組織一份 `OrgChain{edges, updatedAt}`,存在 `omixor_org_chains`(org 主鍵、edges jsonb;刪除組織一併刪)。
一條邊 `{from, to, label}` 表示「from 可以派工作給 to(label 例如 目標、任務;空白 = 任務),to 做完回報給 from」。節點是 `agent:<角色 id>` 或 `user:<email 小寫>`。資料模型在 `model/chain.go`,規則在 `service/chain.go`。

- 讀:組織成員(含角色身分);改:組織管理員,整份取代
- 驗證(400 並說明):節點存在(角色存在、user 是組織成員;角色可寫 id 或名稱、不分大小寫,存成角色 id)、不能指向自己、同一對 from → to 不能重複、不能有循環(錯誤會列出循環的路徑)、label 最多 40 字、最多 500 條邊
- 刪角色、移除成員:相關的邊從存檔拿掉;讀取時也會再過濾一次不存在的節點(規則只看得到還存在的節點)
- 派工:
  - 組織管理員:照舊可以派給任何角色(說明不加前綴)
  - 一般成員:鏈上要有 `user:<自己>` → `agent:<目標>`,否則 403,訊息列出依鏈可以派給誰
  - 角色身分(角色憑證、角色端點):`DelegateTask`,鏈上要有 `agent:<自己>` → `agent:<目標>`;任務 `createdBy = agent:<自己>`,`links` = [憑證綁定的那筆任務] + 那筆任務的 links。伺服器管理員可以帶 `from`(、`taskId`)代角色委派(同 `author` 的規則,例如 omixor-web 內建核心)
  - 執行者(`/mcp/worker`):`dispatch_delegate`,規則同角色身分,要領取驗證碼 `code`
  - 依鏈派的任務(成員、角色),label 寫在說明開頭:`【目標】` + 空行 + 原本的說明(不加新欄位,所以不用改資料表、app 與 web 的任務格式,執行任務的 LLM 也直接看得到)
- 回報:任務變成 `done` 或 `blocked`,建立者是鏈上節點(`agent:<id>` 或 email)而且鏈上有 建立者 → 任務角色 的邊:
  - 建立者是角色:替它排一筆待領取任務「檢視回報:<原標題>」(優先度同原任務;說明帶 done 的 result 或 blocked 的 note 與原任務 id;links = [原任務 id] + 原 links;`createdBy = chain`,所以檢視任務做完不會再回報,不會連鎖)。同一筆原任務已有未結束的檢視任務就不重複排。原任務留一則 `chain` 署名的備註「已回報給 <角色>(T-n)」
  - 建立者是真人:不建任務,原任務留備註「已回報給 <email>」;用 `GET /api/orgs/{org}/agent-tasks?reportTo=me`(或 `user:<email>`)查「回報給我的任務」
- 回報失敗(例如資料庫錯誤)只記操作紀錄(`chain.report.error`),不讓原本的回報失敗

API:

- `GET /api/orgs/{org}/chain`:`{edges, updatedAt}`(成員;角色憑證 `Bearer <agentId>:<secret>` 也可以)
- `POST /api/orgs/{org}/chain`:`{edges}` 整份取代(組織管理員)
- `POST /api/orgs/{org}/agent-tasks/delegate`:`{to, title, instructions?, priority?}` 角色委派(角色憑證;伺服器管理員用 token 可帶 `from`、`taskId`)
- `POST /api/orgs/{org}/agent-tasks/{id}/worker/delegate`:`{code, to, title, instructions?, priority?}` 執行者以任務角色委派
- `GET /api/orgs/{org}/agent-tasks?reportTo=me|user:<email>|agent:<id>`:依鏈回報給這個節點的任務(角色身分只能查 `agent:<自己>`)
- 任務來源:`GET …/agent-tasks?origin=1` 與 `claim` 的 `origin: true` 讓待領取/領到的任務附 `origin`(`{mine, routine?, reason?}`,依呼叫者算;`service/task_origin.go`),omixor-runner 靠它只自動執行擁有者的任務(規則見 `../runner/README.md`);runner 回報的「等擁有者開始」清單在 `GET …/runners` 的 `held`
- `POST /api/orgs/{org}/agent-tasks`(MCP `agent_task_create`):`{agentId, title, instructions?, priority?, issue?, links?}` 派任務;`issue`(key 或內部 id,只能一張)解析成內部 id 放在 `links` 最前面,和 Issue 指派自動排的任務一樣,「需要協助」等依 `links` 找 Issue 的畫面才認得。Issue 不存在、在垃圾桶或呼叫者看不到(受限專案)一律 404、機器碼 `issueNotFound`,不建立任務。委派(`delegate`)的任務會繼承來源任務的 `links`,所以連著 Issue 的任務再委派,下游任務仍連著同一張 Issue

MCP:

- 管理端點:`chain`(讀,邊附 `fromName`、`toName`)、`chain_save`(組織管理員;`edges` 取代全部,或 `add`、`remove`)
- 角色端點:`agent_task_delegate`(`to`、`title`、`instructions?`、`priority?`;來源任務一律是憑證綁定的那筆);`agent_context` 多 `chain: {upstream, downstream}`(每筆 `{node, name, label}`:上游 = 回報給誰,下游 = 可以派給誰)
- 執行者端點:`dispatch_delegate`;`dispatch_claim` 的 `nextSteps` 會列出這個角色依鏈可以委派給誰

## 組織的 actor 名冊

`GET /api/orgs/{org}/actors?kind=&q=&status=`(成員、伺服器管理員;角色憑證不開放;ISS-36 B-4,規格 DOC-13 §3.2)列出組織看得到的 actor(使用者、角色、系統),給選人、@ 提及、署名選單用,不必再各自拼 `members` 與 `agents`。回傳 `[{id, kind, handle, name, email?, status}]`:

- `kind`:`user`、`agent`、`system`;排序依 kind(user、agent、system)再依 handle。`handle`:使用者 = email(小寫)、角色 = 角色 id、系統 = 名稱(`omixor`、`routine`、`chain`…);`name` 是顯示名稱;`email` 只有使用者有
- `status`:`active`;使用者帳號停用 = `disabled`;角色暫停 = `suspended`、角色已刪 = `retired`(舊紀錄仍指向它,預設不列)
- 範圍(同 `ResolveActor`):使用者只列這個組織的成員,而且要有使用者列(未註冊使用者的 actor 不會出現,也不能被探測);角色只列這個組織的;其他組織的人與角色不會出現。非成員 403
- 篩選:`kind=`(不認得的 400);`q=` handle 或顯示名稱的前綴(不分大小寫,可帶前導 `@`);`status=`(空 = 不含退役,`all` = 全部,或指定單一狀態,例如 `retired`)
- 程式:`service.ListOrgActors`(`service/actors_list.go`)、`client.ListActors`。MCP 沒有新增工具:要看組織的人與角色用既有的 `agents`、`orgs`

## 訊息頻道

把需要合作的人(組織成員)與虛擬角色拉進同一個頻道對話。頻道可以自由建立,也可以綁一個 Issue。**@ 一個角色只通知、不排任務**:角色下次執行時,`agent_context` 的 `mentions` 看得到提到它的未讀訊息,自己決定要不要回。資料模型在 `model/channel.go`,規則在 `service/channel.go`。

- 頻道 `{id: "CH-<n>", name, topic, issueId(沒綁是 ""), members: [節點], createdBy, createdAt, updatedAt}`;列表多 `unread`(我的未讀數)、`lastMessageAt`。成員是節點(同組織鏈):`agent:<角色 id>`、`user:<email 小寫>`
- 訊息 `{id: "M-<n>"(每個頻道各自編號), channelId, author: 節點, text(Markdown), mentions: [節點], at}`
- 已讀:每個成員每個頻道一筆 `{channelId, member, lastRead(訊息號碼), at}`,只會往前;發訊息時作者的已讀跟著標到那一則。未讀 = 號碼大於 lastRead 而且作者不是自己
- 存放:`omixor_channels`(主鍵 (org, id);`(org, issue_id)` 唯一索引擋同一個 Issue 兩個頻道)、`omixor_channel_messages`(主鍵 (org, channel_id, id))、`omixor_channel_reads`(主鍵 (org, channel_id, member));刪除組織一併刪

規則:

- 建立:組織成員(建立者自動是成員);角色身分不能建。名稱必填、最多 80 字;主題最多 500 字
- 成員輸入:`agent:<id 或名稱>`、`user:<email>`、純 email、純角色 id 或名稱 → 換成節點;角色要存在、人要是組織成員(建立者自己例外,例如不在成員名單的伺服器管理員),否則 400
- 看:頻道成員;組織管理員看得到全部(可讀訊息、改名稱主題、加減成員),但**發訊息要是成員**(管理員要先把自己加進去)。看不到的頻道一律 404(不洩漏存在)
- 頻道成員:讀、發、加減成員、改名稱主題。角色身分(角色憑證):只看與發自己是成員的頻道,不能建、不能改成員或名稱主題
- 綁 Issue:`issueId` 要存在(404);同一個 Issue 只能有一個頻道 —— 已有而且呼叫者看得到就**回傳那個頻道**(200,不新建),看不到 409(訊息帶既有頻道 id,請成員把你加進去)
- 訊息:去頭尾空白後不能空白(400),最多 8000 字
- @ 解析(`model.ParseMentions`):`@` 前面是開頭或非英數時,後面依序比對頻道成員的角色名稱、角色 id、email、完整節點(不分大小寫,取最長的);角色 id、email、節點比對到之後下一個字元是英數或 `-_`(或後面接英數的句點)就不算。**只算頻道成員,不是成員的 @ 直接忽略(不報錯)**,作者自己不算、去重
- 以別人身分(`as`;發訊息也接受 `author`、標已讀也接受 `member`):只有伺服器管理員給的算數(同 Issue 的 `author`,例如 omixor-web 內建核心;MCP 的人類端點已不接受 agent 參數);以角色身分時套用角色的規則。其他人給的忽略
- 刪角色、從組織移除成員:從所有頻道成員拿掉(訊息與作者保留)

API(都在 `/api/orgs/{org}` 底下;角色憑證 `Bearer <agentId>:<secret>` 也可以):

- `GET /channels?issue=`:我看得到的頻道,最近有動靜的在前
- `POST /channels`:`{name, topic?, issueId?, members?}`
- `GET /channels/inbox?for=me|agent:<id>|user:<email>`:`{node, mentions: [{channelId, channelName, id, author, text, at}](未讀、新的在前最多 20 則), channels: [{id, name, unread}]}`;角色身分只能查自己,人只看得到自己也看得到的頻道
- `GET /channels/{id}`、`POST /channels/{id}`(`{name?, topic?}`)
- `POST /channels/{id}/members`:`{add?, remove?}`
- `GET /channels/{id}/messages?since=&before=&limit=`:`{messages, hasMore}`,由舊到新;`since` 是訊息 id(之後最早的 limit 則)或 RFC 3339 時間,沒給是最新的 limit 則;`before` 往前翻頁;limit 預設 50、最多 200。讀訊息不會自動標已讀
- `POST /channels/{id}/messages`:`{text}` → 訊息
- `POST /channels/{id}/read`:`{upTo?}` 標已讀(沒給 = 最新;要是成員)

MCP:

- 管理端點:`channels`(`agent?`、`issue?`;含未讀數)、`channel_create`(`name`、`topic?`、`issue?`、`members?`;回傳多 `created`)、`channel_messages`(`channel`(id 或名稱)、`since?`、`limit?`(預設 50)、`agent?`;讀了算已讀,標到回傳的最後一則)、`channel_post`(`channel`、`text`、`agent?`)。`agent` 的規則同 Issue:伺服器管理員(本機 web)以該角色署名,一般帳號照樣是自己
- 角色端點 `agent_context.tools`:`available`(`name`、`label`)與 `unavailable`(`name`、`label`、`reason` 穩定代碼、`reason_message` 英文短句);處理規則在角色端點 instructions(英文,只寫一次),沒有 per-call `note`。代碼與中英文說明集中在 `service/agenttools.go` 的 `needReasons`(UI 的繁中 `reason` 同一來源)。
- 角色端點:`channels`、`channel_messages`、`channel_post`(一律以憑證的角色);`agent_context` 多 `mentions: {messages: [{channelId, channelName, id, author, authorName, text, at}](最多 20 則), channels: [{id, name, unread}], hint}`
- 執行者端點:沒有頻道工具

## MCP 端點

核心(`mcp` 套件)提供三種 MCP 端點,工具白名單與認證都不同;雲端 server 與本機 web 只負責掛路由與認證。

| | 管理 `/mcp` | 角色 `/mcp/agent` | 執行者 `/mcp/worker` |
|---|---|---|---|
| 給誰 | 人或管理用的 LLM | 領了任務、以虛擬角色工作的 LLM | 領取任務的 LLM(找任務、領取) |
| 認證 | 雲端 `/mcp/org/{org}`(組織在路徑)或統一入口 `/mcp`(組織用 `org` 參數):omixor token;本機 `/mcp`:綁 127.0.0.1 | `Authorization: Bearer <agentId>:<secret>`(領取任務發的憑證,綁一筆任務) | 同管理端點:雲端 `/mcp/worker/{org}` 用 omixor token;本機 `/mcp/worker` 綁 127.0.0.1 |
| 身分 | 呼叫者本人 | 憑證的角色(署名一律是角色) | 呼叫者本人(組織成員) |
| 工具 | 組織、Issue、角色(含新增修改)、派任務、領取、回報、文件櫃(`cabinet`、`docs`、`doc_save`;帶 `agent` 時依該角色的 docAccess)、組織鏈(`chain`、`chain_save`)、訊息頻道(`channels`、`channel_create`、`channel_messages`、`channel_post`) | `agent_context`(含能存取的文件櫃區塊與文件、組織鏈的上下游、頻道裡提到它的未讀訊息)、`agent_tasks`、`agent_task_report`、`agent_task_delegate`、Issue 讀/建/留言、文件櫃(依憑證角色的 docAccess)、訊息頻道(`channels`、`channel_messages`、`channel_post`) | `dispatch_queue`、`dispatch_claim`、`dispatch_status`、`dispatch_report`、`dispatch_comment`、`dispatch_delegate`、`dispatch_release` |

**統一入口(雲端 `/mcp`,ISS-54)**:一個連線操作帳號下所有組織,沒有預設組織。收 `omx_` 使用者 token(可讀寫),也收 OAuth access token `omo_`(第 2 階段:**帳號層級、唯讀**;resource = `<網址>/mcp`,token 不綁組織,組織仍由每次呼叫的 `org` 與即時成員資格決定;只開放 `model.CoreTool.ReadOnly` 的工具,寫入回「此連線是唯讀授權」,寫入預設仍需 `omx_`,使用者在同意畫面明確選「讀寫」(scope `mcp:write`,預設唯讀、不會自動升級)才多開 `model.OAuthWriteTools` 的協作寫入白名單,而且該身分不是伺服器管理員(`Principal.ServerAdmin()` 對 OAuth 寫入身分一律 false)、授權表照舊檢查、稽核 `source = oauth`、沒有自助撤銷介面;同意畫面證明身分以「用 evoleap 登入並允許」(瀏覽器登入,回呼 `/oauth/evoleap/callback`,綁定瀏覽器的 cookie、單一用途交易、evoleap token 用完即撤銷;見 `service/oauth_evoleap.go`)為主,配對碼是備援;綁 `/mcp/org/{org}` 的 OAuth token 與綁 `/mcp` 的不能互用;沒設 `OMIXOR_PUBLIC_URL` 時沒有 OAuth,`omo_` 回 403)。401 帶 `resource_metadata`(`/.well-known/oauth-protected-resource/mcp`)。除 `orgs`、`schema_check` 外,每次工具呼叫都要帶 `org`(必填,讀寫一樣;tools/list 的規格會列出必填的 `org`),沒帶或不是成員的組織會被拒絕(缺 org 的訊息列出可用組織)。每次呼叫各自驗證成員資格並用各自的組織上下文(`Hooks.CallCtx`),同一批請求可混用不同組織;成功結果維持單一 text 區塊,實際使用的組織放在結果的 `_meta`(`{"omixor/org": "<id>"}`);同一個 HTTP 請求內只查一次 `ListOrgs`(請求內快取)。`/mcp/org/{org}` 不變,但帶了與路徑不同的 `org` 參數會被拒絕。`orgs` 在統一入口不標 `current`。`redirect_uri` 允許清單另含 Claude 桌面版 / Agent SDK 的 `claude://claude.ai/mcp-auth-callback/sdk`(只收完全相同的字串);scope 的 `offline_access` 一律容忍但不授予。細節見 omixor 文件櫃 DOC-35《docs/authorization.md》 §0.5。

執行者的標準流程:

1. `dispatch_queue`:看有哪些任務可領(全部啟用角色的待領取、需要協助、我領取中的),依優先度排序
2. `dispatch_claim`:領取(給 `id` 領那一筆;不給就自動挑最優先的,可用 `agent` 限定角色)→ 回傳任務、角色設定、憑證(`credential`:`agentId`、`secret`、`code`、`endpoint`、`expiresAt`)與 `nextSteps`。`code` 是 6 位數的領取驗證碼(由憑證算出,同一次領取不變)
3. 照角色設定與任務說明工作;以角色身分寫入一律用執行者端點的工具,帶任務 `id` 與 `code`(伺服器確認呼叫者是領取者、驗證碼是這次領取的,避免選錯角色),不需要密鑰:
   - `dispatch_report`:`status: inProgress`(附 `note`)回報進度並續約(至少每小時;逾時會被自動退回待領取);做完 `status: done` 並寫 `result`;需要人決定 `status: blocked` 並在 `note` 提問。`done`/`blocked` 後憑證與驗證碼立刻失效
   - `dispatch_comment`:在任務 `links` 裡的 Issue 留言,署名 `agent:<角色 id>`
   - `dispatch_delegate`:依組織鏈把工作委派給這個角色的下游角色(`to`、`title`、`instructions?`、`priority?`;`dispatch_claim` 的 `nextSteps` 會列出可以委派給誰)
   - 操作紀錄除了角色,另記一筆實際呼叫的人(`agent.task.worker.report`、`agent.task.worker.comment`、`agent.task.worker.delegate`)
4. 直接連角色端點的程式(不經執行者端點)才用 `secret`:`Authorization: Bearer <agentId>:<secret>` 連 `credential.endpoint`
5. 中途放棄:`dispatch_release`(領取者本人或組織管理員),任務退回待領取;`dispatch_status` 可查自己領取中的任務與鎖定剩餘時間

相關 API:`POST /api/orgs/{org}/agent-tasks/{id}/worker/report`(`{code, status?, result?, note?, links?}`)、`/worker/comment`(`{code, issueId, comment}`)、`POST /api/orgs/{org}/agents-import`(`{agents, tasks}`,第一次搬資料)、`POST /api/orgs/{org}/agent-tasks/claim-next`(`{agentId?}`)、`POST /api/orgs/{org}/agent-tasks/{id}/release`(`{reason?}`)。

## 測試

```bash
go test ./...
```

**OAuth 組織管理員(`mcp:admin`)**:在 `mcp:write` 之上,同意畫面(客戶端有要求才出現第三個選項)讓是組織管理員的使用者再多開 `model.OAuthAdminTools`(`agent_upsert`、`chain_save`、`project_save`、`cabinet_layout_save`、`incident_declare`、`incident_update`)。每次呼叫統一入口都即時確認呼叫者是該 `org` 的管理員(否則 `org_admin_required`),讀寫授權呼叫得到 `oauth_admin_scope_required`;角色憑證、替角色排任務、commit 寫入等仍禁止,且永遠不是伺服器管理員。詳見 omixor 文件櫃 DOC-35《docs/authorization.md》。

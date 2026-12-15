// Package api 是核心的 HTTP 路由。回應:成功 {"result": …}(登入與 /api/auth/me 例外,欄位在最上層),失敗 {"error": "…"} 加狀態碼。
//
//	POST /api/auth/evoleap                     {token, device} → {token, tokenId, expiresAt, user}(不用登入,有頻率限制)
//	POST /api/auth/ldap                        {username, password, device} → 同上(LDAP 帳密換 token;伺服器有設 OMIXOR_LDAP_URL 才啟用,沒啟用 404;
//	                                           第一次通過的人自動建成一般使用者,OMIXOR_LDAP_ADMINS 名單上的是伺服器管理員;帳號或密碼錯 401 同一句話)
//	POST /api/auth/gitlab/start | /api/auth/gitlab、GET /api/auth/gitlab/login | callback   GitLab 登入(CLI / 客戶端;契約見 gitlab.go)
//	GET  /api/auth/me                          {user, token}
//	POST /api/auth/logout                      撤銷目前這個 token
//	POST /api/auth/pair                        已登入的使用者產生手機配對碼 → {code, expiresAt}(一次性、5 分鐘;見 service/pair.go)
//	POST /api/auth/pair/claim                  {code, device} → 同 /api/auth/evoleap(不用登入,跟登入共用頻率限制;失敗一律 401 同一句話)
//
// 「誰」欄位的輸出(ISS-36 C-3):凡是回傳「誰」的欄位,舊的相容字串照舊,旁邊並存 actor 物件 model.ActorView
// {id, kind(user|agent|system), handle, name, email?(使用者), status};查不到的 actor(舊資料)整個欄位省略,name、handle 是「現在」的值:
//
//	Issue        createdBy→createdByActor、assignee→assigneeActor、deletedBy→deletedByActor;留言 author→authorActor
//	文件         author→authorActor
//	任務         createdBy→createdByActor、claimedBy→claimedByActor;備註 author→authorActor
//	頻道         createdBy→createdByActor、members→memberActors(順序同 members);訊息 author→authorActor、mentions→mentionActors(順序同);已讀 member→memberActor;inbox node→nodeActor、mentions[].author→authorActor
//	組織鏈       邊 from→fromActor、to→toActor
//	事件         commander→commanderActor、createdBy→createdByActor;時間軸 actor({kind,id} 相容)→actorRef
//	稽核         userId/email 旁邊 actorRef;成員 userId/email 旁邊 actorRef
//	系統設定、功能開關、MCP 設定、整合(GitHub/GitLab) updatedBy→updatedByActor
//
// 輸入端不變(接受 actor id、handle、@handle、email、agent:<handle>、user:<x>);讀出再寫回只看相容字串。
//
//	GET  /api/orgs                             我能用的組織(伺服器管理員是全部;myRole 是我的角色)
//	POST /api/orgs                             {id, name, symbol?, color?, note?} 建立組織(伺服器管理員)
//	PUT  /api/orgs/{org}                       {name, symbol?, color?, note?} 修改組織外觀(該組織管理員或伺服器管理員)
//	GET  /api/orgs/{org}/members               成員
//	GET  /api/orgs/{org}/actors?kind=&q=&status=   組織看得到的 actor [{id, kind(user|agent|system), handle, name, email?(使用者), status(active|disabled|suspended|retired)}](成員、伺服器管理員;q = handle 或名稱前綴;status 空 = 不含退役,all = 全部)
//	POST /api/orgs/{org}/members               {email, role} 加入或改角色(組織管理員)
//	POST /api/orgs/{org}/members/remove        {email}
//	Issue 的 {id}:內部 id(UUIDv7)、目前或舊的 key(ISS-<n>、<專案代號>-<n>,不分大小寫)都可以;回應帶 key、project、version
//	GET  /api/orgs/{org}/issues?q=&status=&priority=&label=&repo=&assignee=&project=&sort=&deleted=1
//	                                           project:"" 全部、"-" 只看組織層級、PRJ-<n> 那個專案;deleted=1 列垃圾桶(組織管理員)
//	                                           Issue 列表;不帶參數 = 全部(新的在前)。規則只在 core(model/issue_query.go):
//	                                           q 搜尋標題、內文、留言、編號、標籤(空白分隔的每個字都要有,不分大小寫);status open|closed|all;
//	                                           label 不分大小寫完全相同;repo 不分大小寫,github:/gitlab: 前綴一邊沒寫就忽略;
//	                                           repo、assignee 給 "(none)" = 沒標記/沒指派的;sort priority|status|updated(不給 = 不排序)
//	GET  /api/orgs/{org}/issues/board?q=&priority=&label=&repo=&assignee=
//	                                           看板 {columns:[{key,title,dropStatus,issues}], labels, total, matched}:
//	                                           待處理(open、沒有負責人)、進行中(open、有負責人:指派給角色或被人、角色接受)、已完成(closed),每欄依優先度 → 最近更新 → 編號;
//	                                           dropStatus 是拖進該欄要套的 status(和 Issue 現在的相同就不用改)
//	POST /api/orgs/{org}/issues                {title, body, priority, labels, source, link, repo?, project?, author} 建立
//	GET  /api/orgs/{org}/issues/{id}
//	POST /api/orgs/{org}/attachments           {data: base64} 上傳圖片(PNG、JPEG、GIF、WebP,10 MB)→ {id}
//	GET  /api/orgs/{org}/attachments/{id}      → {type, data: base64}
//	POST /api/orgs/{org}/issues/{id}           {title?, body?, appendBody?, status?, priority?, labels?, source?, link?, repo?, assignee?, project?, version?, comments?, author?} 修改
//	                                           (comments:伺服器管理員整份取代;其他人只能新增、不能改或刪已有的,見 service.IssuePatch;留言請改用 …/comments)
//	                                           project = 搬專案(發新 key,舊 key 留在別名表);version 或 If-Match 標頭 = 樂觀鎖,版本不符 409 {error, current, currentVersion}
//	POST /api/orgs/{org}/issues/{id}/accept    接受 Issue:呼叫者成為負責人(assignee)、Issue 進行中,回傳 Issue;已關閉或已被別人接受 409,已是自己冪等(人、角色憑證都可以)
//	POST /api/orgs/{org}/issues/{id}/release   放回:取消負責人、退回待處理(目前的接受者或組織管理員,別人 403;沒人接受冪等),回傳 Issue
//	POST /api/orgs/{org}/issues/{id}/comments  {text, author?} 新增一則留言(成員、角色;只附加這一則,回傳新增後的 Issue;author 只有伺服器管理員的有效)
//	POST /api/orgs/{org}/issues/{id}/restore   從垃圾桶拿回來(組織管理員)
//	POST /api/orgs/{org}/issues/{id}/purge     永久刪除(組織管理員)
//	POST /api/orgs/{org}/issues/{id}/delete    丟進垃圾桶(軟刪除;組織成員)
//	GET  /api/orgs/{org}/issues/export         整份(組織管理員;?deleted=1 連垃圾桶裡的一起,帶 deletedAt)
//	POST /api/orgs/{org}/issues/import         {issues} 第一次搬資料用(組織管理員;已經有 Issue 就拒絕)
//	commits 與 Issue 的連結(回報、查詢、同步位置、手動連結):路由與格式見 commits.go
//
//	GET  /api/orgs/{org}/agents                虛擬角色(成員;角色憑證只看到自己)
//	POST /api/orgs/{org}/agents                {id?, name, role, instructions, active, symbol, color, docAccess, routines} 新增或修改(組織管理員;沒給 active 視為 true)
//	                                           baseRevision?(GET 回應每個角色的 revision)= 樂觀鎖:別人改過或刪掉 409 {error, code: agentChanged, current?};不帶 = 無鎖覆蓋
//	GET  /api/orgs/{org}/agents/{id}
//	POST /api/orgs/{org}/agents/{id}/delete    {transferTo?} 刪除(組織管理員)。名下有任務(任何狀態)時 409 {error, code: agentHasTasks, agent, taskCounts(各狀態筆數), total}:
//	                                           要帶 transferTo(目標角色)才會在同一個交易裡轉移任務(進行中的退回待領取、憑證作廢)、Issue 指派改給目標、組織鏈與頻道成員拿掉、再刪角色;不能轉給自己或停用的角色
//	POST /api/orgs/{org}/agent-tasks/transfer  {from, to, scope?} 不刪角色的單獨轉移(組織管理員;scope = all 全部 | open 只轉待領取與需要協助,空 = open)→ {from, to, scope, byStatus, total, released}
//	GET  /api/orgs/{org}/agent-tasks?agent=&status=   任務(status:open、all 或單一狀態;預設 all)
//	POST /api/orgs/{org}/agent-tasks           {agentId, title, instructions, priority, links} 派任務(組織管理員)
//	GET  /api/orgs/{org}/agent-tasks/{id}
//	GET  /api/orgs/{org}/agent-tasks/{id}/preview  開始前看的全部內容(任務、連到的內容、角色定義)與綁定它的 digest(組織成員)
//	POST /api/orgs/{org}/agent-tasks/claim     {agentId, taskId?} 領取 → {agent, task, credential};沒任務時 task 是 null(組織成員)
//	POST /api/orgs/{org}/agent-tasks/{id}/claim   {agentId} 領取指定任務
//	POST /api/orgs/{org}/agent-tasks/claim-next   {agentId?} 從全部啟用角色的待領取任務挑最優先的一筆領走(可限定角色)→ 同 claim
//	POST /api/orgs/{org}/agent-tasks/{id}/release {reason?} 放棄領取,退回待領取(領取者本人或組織管理員)
//	POST /api/orgs/{org}/agent-tasks/{id}/report  {status?, result?, note?, links?} 回報(成員;角色憑證只能回報綁定的任務)
//	POST /api/orgs/{org}/agent-tasks/{id}/cancel | /requeue   取消、重新排隊(組織管理員)
//	POST /api/orgs/{org}/agent-tasks/{id}/reply   回覆需要協助的任務(記成備註並退回待領取;組織管理員)
//	GET  /api/orgs/{org}/agent-tasks?reportTo=me|user:<email>|agent:<id>   依組織鏈回報給這個節點的任務
//
//	GET  /api/orgs/{org}/chain                 組織鏈 {edges: [{from, to, label}], updatedAt}(成員;角色憑證也可以)
//	POST /api/orgs/{org}/chain                 {edges} 整份取代(組織管理員;節點不存在、自環、重複、循環回 400)
//	POST /api/orgs/{org}/agent-tasks/delegate  {to, title, instructions?, priority?} 依組織鏈委派(角色憑證;伺服器管理員可帶 from、taskId)
//	POST /api/orgs/{org}/agent-tasks/{id}/worker/delegate {code, to, title, instructions?, priority?} 執行者以任務角色委派
//	POST /api/orgs/{org}/agent-tasks 的一般成員:鏈上要有 user:<自己> → agent:<目標>(管理員不受限)
//	  credential = {agentId, taskId, secret, expiresAt}:密鑰只在領取時給一次,伺服器只存雜湊;
//	  連角色端點 /mcp/agent 用 Authorization: Bearer <agentId>:<secret>(見 core/mcp、server)
//	Issue 的 POST(建立、修改)多一個 assignee(角色 id):指向存在的角色(不存在 400)且啟用時自動替它排任務
//	Issue 的 repo:所屬程式碼倉庫,owner/name(GitHub)或 group/sub/project(GitLab),可加 github:、gitlab: 前綴;
//	  只允許英數與 - _ . / :、最長 200,不合格 400;修改時給 "" = 清除;沒標記時 JSON 不帶 repo
//
//	GET  /api/orgs/{org}/projects              專案 [{id, name, description, createdAt, updatedAt}](成員;角色憑證也可以;依建立順序)
//	POST /api/orgs/{org}/projects              {name, description?} 新增 → PRJ-<n>(組織管理員;名稱必填、組織內不重複)
//	GET  /api/orgs/{org}/projects/{id}
//	PUT  /api/orgs/{org}/projects/{id}         {name?, description?} 修改(組織管理員)
//	POST /api/orgs/{org}/projects/{id}/delete  刪除(組織管理員;專案裡還有文件 409;連同專案的文件櫃結構)
//	  只有文件櫃分專案;下面文件櫃的端點都可以帶 ?project=<專案 id>(或 body 的 project),沒給 = 未分專案(和以前一樣);不存在的專案 404
//	GET  /api/orgs/{org}/cabinet?project=      文件櫃:{project?, layout, docs, layoutSaved}(成員;角色憑證只看到 docAccess 能讀的文件)
//	POST /api/orgs/{org}/cabinet/layout        {project?, layout} 改結構(組織管理員;被拿掉的區塊、頁籤裡不能還有這個專案的文件)。
//	                                           expectedVersion?(GET cabinet 的 layoutVersion)= 樂觀鎖:版本不符 409 {error, currentVersion};不帶 = 無鎖覆蓋(舊客戶端)。回應多帶 layoutVersion(新版本)
//	POST /api/orgs/{org}/cabinet/import        {layout?, docs?} 第一次搬資料用(組織管理員;已經有文件就拒絕,已經有結構就略過結構;結構存成未分專案的)
//	GET  /api/orgs/{org}/docs?project=         專案的文件(新的在前;角色憑證只看到能讀的)
//	POST /api/orgs/{org}/docs                  {project?, title, body, section, tab?, tags, author?} 新增 → DOC-<n>(組織內唯一;依範本檢查必填欄位)
//	GET  /api/orgs/{org}/docs/{id}             文件(不用帶 project;project 欄位是所屬專案,未分專案不帶;多帶 version = 內文版本,POST 修改的回應也有)
//	GET  /api/orgs/{org}/docs/{id}/template    文件套用的範本 {template: {docId, html, css} | null}(權限同讀文件;只找所在專案與未分專案的範本)
//	POST /api/orgs/{org}/docs/{id}             {project?, title?, body?, appendBody?, section?, tab?, tags?, baseVersion?} 修改;給 section 就是搬移;
//	                                           給 project 就是搬到那個專案(空字串 = 未分專案;沒給 section 時沿用原本位置,目標專案的結構要有)
//	  角色的 docAccess:沒有前綴的 key 只適用未分專案;"<專案 id>:<區塊 id 或頁籤網址>" 適用那個專案
//	POST /api/orgs/{org}/docs/{id}/delete      刪除(成員;角色憑證不行)
//
//	GET  /api/orgs/{org}/channels?issue=       訊息頻道:我看得到的(成員;組織管理員是全部;角色憑證只看到自己是成員的),附 unread、lastMessageAt
//	POST /api/orgs/{org}/channels              {name, topic?, issueId?, members?} 建立(組織成員;建立者自動是成員;Issue 已有頻道 → 回傳那個或 409)
//	GET  /api/orgs/{org}/channels/inbox?for=   提到 me|agent:<id>|user:<email> 的未讀訊息(最多 20 則)與所在頻道的未讀數
//	GET  /api/orgs/{org}/channels/{id}
//	POST /api/orgs/{org}/channels/{id}         {name?, topic?} 修改(頻道成員或組織管理員)
//	POST /api/orgs/{org}/channels/{id}/members {add?, remove?} 加減成員(頻道成員或組織管理員;角色憑證不行)
//	GET  /api/orgs/{org}/channels/{id}/messages?since=&before=&limit=   {messages, hasMore}(由舊到新)
//	POST /api/orgs/{org}/channels/{id}/messages {text} 發訊息(頻道成員;@ 只算成員)
//	POST /api/orgs/{org}/channels/{id}/read    {upTo?} 標已讀(沒給 = 最新)
//	  伺服器管理員可以用 as(或 messages 的 author、read 的 member)以角色或別人的身分操作
//
//	GET  /api/orgs/{org}/activity?before=&limit=   動態牆 {items, next?}(組織成員;看不到的項目不在裡面,見 service/activity.go)
//	POST /api/orgs/{org}/activity              {text, icon?, section?, project?} 寫一則動態(組織成員;署名是呼叫者本人)
//	GET  /api/orgs/{org}/events                即時更新 SSE(組織成員;只通知「有變更」,不帶內容,見 events.go)
//
//	GET  /api/orgs/{org}/incidents             事件(新的在前;成員,角色憑證也可以)
//	POST /api/orgs/{org}/incidents             {title, sev, services?, commander?, commanderName?, impact?, startedAt?, aiSummary?, alertIds?, alertTitles?, timeline?} 宣告 → INC-<n>
//	GET  /api/orgs/{org}/incidents/{id}
//	POST /api/orgs/{org}/incidents/{id}        {status?, note?, finding?, aiSummary?, impact?, title?, sev?, services?, commander?, events?, addFollowUps?, addAlertIds?} 更新
//	POST /api/orgs/{org}/incidents/import      {incidents} 第一次搬資料用(組織管理員;已經有事件就拒絕)
//	GET  /api/orgs/{org}/decisions?status=&kind=&issue=&mine=1   待決定 / 需要協助(成員,角色憑證也可以;只列看得到的:來源 Issue 在受限專案的依專案可見性)
//	POST /api/orgs/{org}/decisions             {kind?, title, body, options?, sourceIssue?, blocks?} 提出 → DEC-<n>(署名一律是呼叫者本人,沒有指定「誰」的欄位)
//	GET  /api/orgs/{org}/decisions/summary | /decisions/{id}   摘要(來源 Issue key → open / decided 筆數)| 單筆(看不到的 404)
//	POST /api/orgs/{org}/decisions/{id}/answer | withdraw | reopen | to-issue   處理(只有人)| 撤回(建立者或管理員)| 重新開啟(管理員或原處理人)| 由它開 Issue(只有人);說明見 decision.go
//	  伺服器管理員可以用 actor({kind, id})或 author 指定執行者(見 service/incident.go)
//
//	選用模組(core/module;入口程式 import 才有,沒編進來的模組路由 404):
//	GET  /api/modules                          這台編進來的選用模組 [{id, name, description?, features}](登入者;角色憑證也可以)
//	GET|POST /api/orgs/{org}/integrations/github|gitlab(/import)   GitHub、GitLab 設定,模組 integrations(說明見 core/modules/integrations/module.go)
//	GET|POST /api/orgs/{org}/integrations/credentials[/{kind}[/delete|/test]]  組織憑證(write-only,核心機制 core/orgcreds,種類由模組登記;這兩組路由不屬於模組,沒編進模組也在)
//	GET .../integrations/github|gitlab|gcp/…  用組織憑證的唯讀資料(模組 integrations)
//
//	外部 MCP 閘道的登記(功能開關 mcpGateway;沒開時 GET 回 enabled = false 與空清單、寫入回 403;規則在 service/mcp.go):
//	GET  /api/orgs/{org}/mcp-servers           {enabled, note?, servers, grants, canEdit}(成員看完整設定;角色憑證只看到自己有權限的伺服器與自己的權限,
//	                                           伺服器不含 command、args、cwd、envNames、url、headerNames,工具規則只留權限內的)
//	POST /api/orgs/{org}/mcp-servers           {id, name?, description?, transport?, command?, args?, cwd?, envNames?, url?, headerNames?, enabled?, toolDefault?}
//	                                           新增或修改(組織管理員;帶 env、headers、secrets、token 這類密鑰值一律 400:core 只記名稱;
//	                                           command、args、cwd、url 裡看起來像密鑰的值也 400,見 model.CheckMCPLaunch、NormalizeMCPURL)
//	                                           密鑰要當參數傳:args 寫 ${名稱}(名稱要在 envNames),App 啟動時用該裝置的密鑰代入
//	POST /api/orgs/{org}/mcp-servers/{id}/delete   刪除(角色權限裡的這台一併拿掉)
//	POST /api/orgs/{org}/mcp-servers/{id}/tools    {sync?: [{name, title?, description?}], prune?, rules?: [{name, enabled?, confirm?}]} 同步工具清單、改規則
//	POST /api/orgs/{org}/mcp-grants            {agentId, grants: [{server, all?, tools?}]} 整份取代角色的權限(all = 這台開著的全部工具;
//	                                           沒給 tools 也沒給 all 視為全部、存成 all = true;tools 只有空白字串 400)
//	                                           工具名比對(規則、權限)不分大小寫,- 與 _ 視為相同
//	POST /api/orgs/{org}/mcp-tools/resolve     {agentId?, tools: [{server, name}]} → {enabled, tools: [{server, name, qualified, allowed, confirm, reason?}]}
//	                                           (成員;App 的閘道列工具、呼叫前用;agentId 空 = 一般成員)
//	  只存非機密設定;token、CA 憑證檔、不驗證憑證、用哪個本機連線都留在各裝置(見 core/modules/integrations/model.go)
//
//	功能開關分兩層,都存在 core(實際可用 = 系統層開放 && 組織層開 && 頁面規則;規則在 service/system.go,清單在 model/features.go):
//	GET  /api/system/features                  系統層(整台伺服器) {features: [{key, name, description, parent?, edition, experimental, experimentalNote?, default,
//	                                           required?, systemDefault, on, available, changed}], saved, updatedAt?, updatedBy?, canEdit}(任何登入的使用者;角色憑證不行)
//	POST /api/system/features                  {features?: {key: bool}, reset?: [key]} 修改系統層(伺服器管理員;沒登記的 key、關必要功能 400)
//	GET  /api/system/schema-check              資料庫結構檢核(伺服器管理員,唯讀) {ok, tables: [{table, missingColumns, extraColumns, typeMismatches: [{column, expected, actual}],
//	                                           primaryKeyMismatch?: {expected, actual}, ok}], missingTables, orphanTables}(沒有使用資料庫的伺服器 400;角色憑證 403)
//	GET  /api/orgs/{org}/system                組織層(只列系統層有開放的功能) {features: [{…同上的功能欄位, enabled, on, changed, system}], saved, updatedAt?, updatedBy?,
//	                                           serverFeatures: {key: bool}, edition(過時:系統層開放了原本開發版的功能時是 dev), canEdit}
//	                                           (成員;角色憑證也可以;App 與 web 不另外寫清單)
//	POST /api/orgs/{org}/system                {features?: {key: bool}, reset?: [key]} 修改組織層(組織管理員;沒登記的 key、關必要功能 400;系統層沒開放的功能 400)
//
//	GET  /api/orgs/{org}/templates             可用的組織樣板 [{id, name, description, feature, agents, channels, docs, edges}](成員;功能開關關閉的不列)
//	GET  /api/orgs/{org}/templates/{id}?scenarios=1 預覽 {template, items: [{kind, name, status: create|skip, detail?}], created, skipped, suggestAutoReply, canApply}
//	POST /api/orgs/{org}/templates/{id}/apply  {scenarios?: bool} 套用(組織管理員;scenarios = 帶入模擬情境;已存在的略過)→ 同上,status 是 created|skipped|failed;功能開關關閉 403;系統層沒開放該功能 404
//	POST /api/orgs/{org}/diagram/render         {kind: wireframe|flowchart|mermaid, spec: 字串或物件} → {svg, width, height, warnings} 或 {error}(成員;純渲染不存資料;內容上限 256KiB、逾時 5 秒、同時 4 個,說明見 diagram.go)
//
//	GET  /api/admin/users | POST {email, role?, disabled?}   (伺服器管理員,以下同)
//	POST /api/admin/users/disable {email, disabled}          停用或啟用已經存在的使用者(停用時撤銷這個人全部的 token、web session 與 OAuth 授權)
//	GET  /api/admin/auth | POST /api/admin/auth/test         登入方式的唯讀狀態與 LDAP 連線測試(見 auth_status.go)
//	GET|POST /api/admin/auth/ldap | POST /api/admin/auth/ldap/test  網頁設定 LDAP(只收瀏覽器登入的伺服器管理員)
//	POST /api/admin/users/oauth-revoke {email}               撤銷這個人全部的 OAuth 授權 → {revoked: 列數}
//	GET  /api/admin/tokens | POST /api/admin/tokens/{id}/revoke
//	GET  /api/admin/audit?limit=
//
// 舊路徑(現有的 app 與 CLI 還在用,行為相同):/api/issues/{org}…、/api/admin/issues/{org}/export|import
package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"omixor-core/httperr"
	"omixor-core/model"
	"omixor-core/service"
)

type API struct {
	Svc *service.Service
	// Session 宿主(console)才設的瀏覽器 session 與限制;nil = 只收 Bearer(omixor server,行為不變),見 websession.go
	Session *Session
	// RejectWebBearer 宿主(omixor server)不收 web session 當 Bearer:不管有沒有開瀏覽器畫面都要擋(畫面關掉後,發出去的 session 還沒到期)
	RejectWebBearer bool
	// EventTiming 即時更新的節奏(零值用預設,見 events.go)
	EventTiming EventTiming
}

func New(svc *service.Service) *API { return &API{Svc: svc} }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// opWriter 讓 reply 知道是哪個請求(log 才對得上);Handler 外面包一層
type opWriter struct {
	http.ResponseWriter
	r *http.Request
}

func (o *opWriter) Unwrap() http.ResponseWriter { return o.ResponseWriter }

func (o *opWriter) Flush() {
	if f, ok := o.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// opName 這次請求的操作名稱(路由樣式;沒有就用路徑)
func opName(w http.ResponseWriter) string {
	if o, ok := w.(*opWriter); ok {
		return httperr.Op(o.r)
	}
	return "api"
}

func withOp(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(&opWriter{ResponseWriter: w, r: r}, r)
	})
}

// reply 錯誤的狀態碼、訊息、data 一律走 httperr(資料庫錯誤等內部細節換成通用訊息,原文連同操作名稱進 log)
func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		in := httperr.Report(opName(w), err)
		writeJSON(w, in.StatusOr(500), in.Body())
		return
	}
	writeJSON(w, 200, map[string]any{"result": v})
}

// ifMatchVersion If-Match 標頭的版本號(例如 3 或 "3");沒有或不是數字回 false
func ifMatchVersion(r *http.Request) (int, bool) {
	h := strings.Trim(strings.TrimSpace(r.Header.Get("If-Match")), `"`)
	h = strings.TrimPrefix(h, "W/")
	h = strings.Trim(h, `"`)
	if h == "" {
		return 0, false
	}
	v, err := strconv.Atoi(h)
	return v, err == nil
}

func read(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return err
	}
	return json.Unmarshal(b, v)
}

// bad 請求內容不是合法的 JSON 等(只有解析器的訊息,沒有內部細節;掃描測試的白名單)
func bad(w http.ResponseWriter, err error) {
	writeJSON(w, 400, map[string]any{"error": "格式錯誤:" + err.Error()})
}

type handler func(w http.ResponseWriter, r *http.Request, p *model.Principal)

func (a *API) authed(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := a.principal(r)
		if err != nil {
			reply(w, nil, err)
			return
		}
		h(w, r, p)
	}
}

// loginRoutes 不用登入就能呼叫的登入端點與手機配對(宿主可以整組不掛,見 Session.NoLoginRoutes)
func (a *API) loginRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/evoleap", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Token  string `json:"token"`
			Device string `json:"device"`
		}
		if err := readSmall(w, r, &in); err != nil {
			bad(w, err)
			return
		}
		res, err := a.Svc.LoginWithEvoleap(in.Token, in.Device, service.ClientIP(r))
		if err != nil {
			reply(w, nil, err)
			return
		}
		writeJSON(w, 200, res)
	})
	mux.HandleFunc("POST /api/auth/ldap", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Device   string `json:"device"`
		}
		if err := readSmall(w, r, &in); err != nil {
			bad(w, err)
			return
		}
		res, err := a.Svc.LoginWithLDAP(in.Username, in.Password, in.Device, service.ClientIP(r))
		if err != nil {
			reply(w, nil, err)
			return
		}
		writeJSON(w, 200, res)
	})
	a.gitlabRoutes(mux) // GitLab 登入(gitlab.go)
	mux.HandleFunc("POST /api/auth/pair", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		c, err := a.Svc.CreatePairCode(p)
		reply(w, c, err)
	}))
	mux.HandleFunc("POST /api/auth/pair/claim", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code   string `json:"code"`
			Device string `json:"device"`
		}
		if err := readSmall(w, r, &in); err != nil {
			bad(w, err)
			return
		}
		res, err := a.Svc.ClaimPairCode(in.Code, in.Device, service.ClientIP(r))
		if err != nil {
			reply(w, nil, err)
			return
		}
		writeJSON(w, 200, res)
	})
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	if a.Session == nil || !a.Session.NoLoginRoutes {
		a.loginRoutes(mux)
	}
	mux.HandleFunc("GET /api/auth/me", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		writeJSON(w, 200, map[string]any{"user": p.User, "token": p.Token})
	}))
	mux.HandleFunc("POST /api/auth/logout", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		reply(w, true, a.Svc.Logout(p))
	}))

	// 組織與成員
	mux.HandleFunc("GET /api/orgs", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		l, err := a.Svc.ListOrgs(p)
		reply(w, l, err)
	}))
	mux.HandleFunc("POST /api/orgs", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in model.Org
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		o, err := a.Svc.CreateOrgWith(p, in)
		reply(w, o, err)
	}))
	mux.HandleFunc("PUT /api/orgs/{org}", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in model.Org
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		if in.ID != "" && in.ID != r.PathValue("org") { // id 不能改:body 的 id 和路徑對不上就拒絕,不默默改寫
			reply(w, nil, &service.Error{Code: 400, Msg: "組織 id 不能改"})
			return
		}
		in.ID = r.PathValue("org")
		if err := a.Svc.UpdateOrg(p, in); err != nil {
			reply(w, nil, err)
			return
		}
		o, err := a.Svc.Store.GetOrg(in.ID)
		reply(w, o, err)
	}))
	mux.HandleFunc("POST /api/orgs/{org}/delete", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		reply(w, true, a.Svc.DeleteOrg(p, r.PathValue("org")))
	}))
	mux.HandleFunc("GET /api/orgs/{org}/members", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		l, err := a.Svc.ListMembers(p, r.PathValue("org"))
		reply(w, l, err)
	}))
	mux.HandleFunc("GET /api/orgs/{org}/actors", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		q := r.URL.Query()
		l, err := a.Svc.ListOrgActors(p, r.PathValue("org"), service.ActorListFilter{Kind: q.Get("kind"), Q: q.Get("q"), Status: q.Get("status")})
		reply(w, l, err)
	}))
	mux.HandleFunc("POST /api/orgs/{org}/members", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct{ Email, Role string }
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		m, err := a.Svc.SaveMember(p, r.PathValue("org"), in.Email, in.Role)
		reply(w, m, err)
	}))
	mux.HandleFunc("POST /api/orgs/{org}/members/remove", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct{ Email string }
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		reply(w, true, a.Svc.RemoveMember(p, r.PathValue("org"), in.Email))
	}))

	// Issue(新路徑與舊路徑)
	for _, base := range []string{"/api/orgs/{org}/issues", "/api/issues/{org}"} {
		mux.HandleFunc("GET "+base, a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			l, err := a.Svc.QueryIssues(p, r.PathValue("org"), model.ParseIssueQuery(r.URL.Query()))
			reply(w, l, err)
		}))
		mux.HandleFunc("GET "+base+"/board", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			b, err := a.Svc.IssueBoard(p, r.PathValue("org"), model.ParseIssueQuery(r.URL.Query()))
			reply(w, b, err)
		}))
		mux.HandleFunc("POST "+base, a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			var in service.IssueInput
			if err := read(r, &in); err != nil {
				bad(w, err)
				return
			}
			i, err := a.Svc.CreateIssue(p, r.PathValue("org"), in)
			reply(w, i, err)
		}))
		mux.HandleFunc("GET "+base+"/{id}", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			i, err := a.Svc.GetIssue(p, r.PathValue("org"), r.PathValue("id"))
			reply(w, i, err)
		}))
		mux.HandleFunc("POST "+base+"/{id}", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			var in service.IssuePatch
			if err := read(r, &in); err != nil {
				bad(w, err)
				return
			}
			if in.Version == nil { // body 的 version 優先;沒有時看 If-Match 標頭(值是 version,可以帶引號)
				if v, ok := ifMatchVersion(r); ok {
					in.Version = &v
				}
			}
			i, err := a.Svc.UpdateIssue(p, r.PathValue("org"), r.PathValue("id"), in)
			reply(w, i, err)
		}))
		mux.HandleFunc("POST "+base+"/{id}/comments", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			var in service.CommentInput
			if err := read(r, &in); err != nil {
				bad(w, err)
				return
			}
			i, err := a.Svc.AddIssueComment(p, r.PathValue("org"), r.PathValue("id"), in)
			reply(w, i, err)
		}))
		mux.HandleFunc("POST "+base+"/{id}/accept", a.authedOrAgent(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			i, err := a.Svc.AcceptIssue(p, r.PathValue("org"), r.PathValue("id"))
			reply(w, i, err)
		}))
		mux.HandleFunc("POST "+base+"/{id}/release", a.authedOrAgent(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			i, err := a.Svc.ReleaseIssue(p, r.PathValue("org"), r.PathValue("id"))
			reply(w, i, err)
		}))
		mux.HandleFunc("POST "+base+"/{id}/delete", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			reply(w, true, a.Svc.DeleteIssue(p, r.PathValue("org"), r.PathValue("id")))
		}))
		mux.HandleFunc("POST "+base+"/{id}/restore", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			i, err := a.Svc.RestoreIssue(p, r.PathValue("org"), r.PathValue("id"))
			reply(w, i, err)
		}))
		mux.HandleFunc("POST "+base+"/{id}/purge", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			reply(w, true, a.Svc.PurgeIssue(p, r.PathValue("org"), r.PathValue("id")))
		}))
	}
	mux.HandleFunc("POST /api/orgs/{org}/attachments", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			Data string `json:"data"` // base64
		}
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		data, err := base64.StdEncoding.DecodeString(in.Data)
		if err != nil {
			bad(w, errors.New("data 不是 base64"))
			return
		}
		id, err := a.Svc.SaveAttachment(p, r.PathValue("org"), data)
		reply(w, map[string]string{"id": id}, err)
	}))
	mux.HandleFunc("GET /api/orgs/{org}/attachments/{id}", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		data, mime, err := a.Svc.GetAttachment(p, r.PathValue("org"), r.PathValue("id"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, map[string]string{"type": mime, "data": base64.StdEncoding.EncodeToString(data)}, nil)
	}))
	for _, base := range []string{"/api/orgs/{org}/issues", "/api/admin/issues/{org}"} {
		mux.HandleFunc("GET "+base+"/export", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			d := strings.ToLower(r.URL.Query().Get("deleted"))
			l, err := a.Svc.ExportIssuesWith(p, r.PathValue("org"), d == "1" || d == "true")
			reply(w, l, err)
		}))
		mux.HandleFunc("POST "+base+"/import", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			var in struct {
				Issues []model.Issue `json:"issues"`
			}
			if err := read(r, &in); err != nil {
				bad(w, err)
				return
			}
			res, err := a.Svc.ImportIssues(p, r.PathValue("org"), in.Issues)
			reply(w, res, err)
		}))
	}

	// 虛擬角色與任務(agents.go)
	a.agentRoutes(mux)
	a.runnerRoutes(mux) // omixor-runner 的狀態、執行紀錄與遠端指令(runners.go)
	a.cabinetRoutes(mux)
	a.projectRoutes(mux)
	a.chainRoutes(mux)
	a.channelRoutes(mux)
	a.incidentRoutes(mux)
	a.activityRoutes(mux)
	a.decisionRoutes(mux)
	a.issueItemRoutes(mux)
	a.commitRoutes(mux)  // commits 與 Issue 的連結(commits.go)
	a.orgCredRoutes(mux) // 組織憑證(orgcreds.go;種類由模組登記)
	a.moduleRoutes(mux)  // 選用模組(modules.go;例如 GitHub、GitLab 設定)
	a.mcpRoutes(mux)
	a.systemRoutes(mux)
	a.templateRoutes(mux)
	a.diagramRoutes(mux) // 圖表渲染(diagram.go)
	a.authStatusRoutes(mux)

	// 伺服器管理
	mux.HandleFunc("GET /api/admin/users", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		l, err := a.Svc.ListUsers(p)
		reply(w, l, err)
	}))
	mux.HandleFunc("POST /api/admin/users", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			Email    string  `json:"email"`
			Role     *string `json:"role"`
			Disabled *bool   `json:"disabled"`
		}
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		u, err := a.Svc.SaveUser(p, in.Email, in.Role, in.Disabled)
		reply(w, u, err)
	}))
	// 只動已經存在的使用者的兩個窄操作(上面的 POST /api/admin/users 還能建帳號、改角色;網頁版只開放這兩個)
	mux.HandleFunc("POST /api/admin/users/disable", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			Email    string `json:"email"`
			Disabled *bool  `json:"disabled"`
		}
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		if in.Disabled == nil {
			bad(w, errors.New("要給 disabled(true 停用、false 啟用)"))
			return
		}
		reply(w, true, a.Svc.SetUserDisabled(p, in.Email, *in.Disabled))
	}))
	mux.HandleFunc("POST /api/admin/users/oauth-revoke", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			Email string `json:"email"`
		}
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		n, err := a.Svc.RevokeUserOAuth(p, in.Email)
		reply(w, map[string]int{"revoked": n}, err)
	}))
	mux.HandleFunc("GET /api/admin/tokens", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		l, err := a.Svc.ListTokens(p)
		reply(w, l, err)
	}))
	mux.HandleFunc("POST /api/admin/tokens/{id}/revoke", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		reply(w, true, a.Svc.RevokeToken(p, r.PathValue("id")))
	}))
	mux.HandleFunc("GET /api/admin/audit", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		l, err := a.Svc.ListAudit(p, n)
		reply(w, l, err)
	}))
	return withOp(mux)
}

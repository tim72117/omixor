# omixor-server

omixor 的線上服務(Cloud Run,服務名稱 `omixor`,網址 https://omixor.io(Cloud Run 網域對應;原本的 https://omixor-340121279179.asia-east1.run.app 仍可用);舊的服務 `omixor-issues` 已關閉公開存取)。這個模組只負責「建置與啟動」:
HTTP 加健康檢查(`server.go`)與進入點(`cmd/omixor-server`);授權、組織、Issue、附件的邏輯都在 `../core`(`omixor-core`,用 `replace` 引用)。

```
cd server
go build ./cmd/omixor-server
docker build -f server/Dockerfile -t omixor-server .   # 在 repo 根目錄
```

**功能開關(兩層,都存在資料庫,不再靠編譯)**:所有功能都編進去(以前的 build tag `dev`、`EDITION`、`OMIXOR_EDITION` 已拿掉)。

- **系統層**:伺服器管理員在「系統」頁決定這台伺服器開放哪些功能(`GET/POST /api/system/features`;任何登入者讀、伺服器管理員改)。
  沒設定過時:原本正式版的功能開放,原本只有開發版的(實驗、範例資料、家庭助理、外部 MCP 閘道)不開放;必要功能永遠開放。
  本機守護服務的本機使用者就是伺服器管理員。
- **組織層**:組織管理員在「設定 › 功能」開關自己組織要用的功能(`GET/POST /api/orgs/{org}/system`)。

實際可用 = 系統層開放 && 組織層開 && 頁面規則。系統層沒開放的功能:`GET /api/orgs/{org}/system` 不列(`serverFeatures` 標 false;
`edition` 是過時的相容欄位)、組織層開/關/reset 回 400、樣板 API 回 404;組織設定裡存著的舊值保留但不生效。

**選用模組(發行組合)**:有些功能做成選用模組(獨立的 Go 套件,在 `init()` 向核心註冊,見 `../core/module`),
由入口程式決定要不要編進去:`cmd/omixor-server/modules.go`、`cmd/omixor-local/modules.go` 用 `import _` 列出要的模組
(同 Caddy 的 xcaddy、CoreDNS 的 plugin.cfg)。沒 import 的模組完全不在執行檔裡:路由 404、功能清單沒有它的功能。

- 發行組合的外掛清單與各外掛的內容見 [core/README 的「plugin 開發與拆除」](../core/README.md#plugin-開發與拆除)(integrations、jira、visitors、voice、facebook;office 只在 omixor-local)。其中 `omixor-core/modules/integrations`(程式碼倉庫:組織的 GitHub、GitLab 設定,功能 `development.repos`,開發進度 › Repositories;另有整合憑證與 GitHub、GitLab、GCP 唯讀資料,功能 `infrastructure.gcp`,見下面「組織整合憑證」)。
- 預設 `go build ./cmd/omixor-server` 編進全部模組(和以前一樣);`go build -tags omixor_minimal ./cmd/omixor-server` 只有核心。
- `GET /api/modules` 列出這台編進來的模組。

環境變數集中定義在 `../core/config/vars.go`,完整列表(名稱、舊名稱、型別、預設、必填、機密)見 [`../docs/configuration.md`](../docs/configuration.md),`omixor-server -h` 也會列出;啟動時一次驗證,有問題用中文一次列完。

**LDAP / Active Directory 登入(自建伺服器用)**:啟動時設 `OMIXOR_LDAP_URL` 就啟用 `POST /api/auth/ldap`
(`{username, password, device}` → 同 `/api/auth/evoleap` 的 token);沒設環境變數也沒在網頁設定過就不啟用(回 404)。環境變數設了但不完整,伺服器**啟動失敗**並說明缺什麼,不會等到有人登入才發現。
LDAP 變數的完整說明在 [`../docs/configuration.md`](../docs/configuration.md)(「LDAP 登入」一節);連線與檢查邏輯在 `../core/ldapauth/ldapauth.go`、`ldap.go`。

- 流程:用服務帳號(`OMIXOR_LDAP_BIND_DN`)搜尋使用者,再用找到的 DN 和使用者輸入的密碼 bind。帳號不存在、被篩選掉(例如停用)、密碼錯,一律回同一句 401。
- 誰能進:通過 LDAP 的人**第一次登入自動建成一般使用者**(不屬於任何組織,要組織管理員用 email 加進去)。
  `OMIXOR_LDAP_ADMINS`(逗號分隔的帳號)是伺服器管理員:每次登入都確認,所以後來才加進名單的人下次登入會升級;從名單拿掉**不會**自動降級,要到使用者管理改。
- email 取目錄的 `mail`;沒有就用 `帳號@OMIXOR_LDAP_EMAIL_DOMAIN`;兩個都沒有就不能建立(403)。
  管理員先用 email 加進名單、還沒登入過的人:**預設不會**自動對上(回 403,說明原因)。目錄的 mail 如果使用者自己改得動(OpenLDAP 常見),能用自己填的 email 接手別人預先加入的身分和組織權限;確定 mail 只有管理員能改(AD 通常是)才設 `OMIXOR_LDAP_TRUST_MAIL=true`,之後第一次 LDAP 登入就會對上。
  email 已經被別的身分(evoleap 或別的 LDAP 帳號)用了就拒絕,不接管。
- LDAP 身分存在使用者的 `evoleap_id` 欄位,加前綴 `ldap:<帳號>`(欄位是唯一的文字,不用改資料庫)。
- 範例(Active Directory,只允許啟用中的帳號):

  ```
  OMIXOR_LDAP_URL=ldap://ad.example.com:389
  OMIXOR_LDAP_START_TLS=true
  OMIXOR_LDAP_BIND_DN=cn=svc-omixor,cn=Users,dc=example,dc=com
  OMIXOR_LDAP_BIND_PASSWORD_FILE=/run/secrets/ldap_password
  OMIXOR_LDAP_BASE_DN=ou=Staff,dc=example,dc=com
  OMIXOR_LDAP_USER_FILTER=(&(sAMAccountName=%s)(userAccountControl=512))
  OMIXOR_LDAP_ADMINS=alice,bob
  ```
- 安全:`ldap://` 沒開 StartTLS 時,使用者密碼在網路上是明碼,啟動紀錄會警告;`OMIXOR_LDAP_INSECURE_SKIP_VERIFY` 只給測試環境。登入有兩層限制:每個來源每分鐘 10 次、LDAP 登入入口整體每分鐘 60 次(與配對、evoleap 登入各自計數,互不影響;來源 IP 由 `OMIXOR_TRUSTED_PROXY_HOPS` 決定,預設 Cloud Run 取 X-Forwarded-For 由右數第 1 個、其他環境用連線位址,見 docs/configuration.md);**每個帳號 10 分鐘內連續輸錯 5 次就先擋 10 分鐘,不再送到 LDAP**(AD 的鎖定是整個網域的,不擋的話任何人都能一直送錯密碼把別人鎖住;不存在的帳號也一樣計算,連不上 LDAP 這類伺服器端錯誤不算輸錯)。
- 網頁版(`/console/`)有 LDAP 帳號密碼登入(見下面「server 操作畫面」);CLI 用 `omixor login --ldap [--username 帳號]`(密碼在終端機隱藏輸入,腳本可由標準輸入給;沒有密碼旗標或環境變數;`omixor-runner login --ldap`、`omixor-voice-agent login --ldap` 相同)。Mac App 還沒有 LDAP 登入畫面。
- **在網頁設定**(`/console/` 設定 › 認證;沒設 `OMIXOR_LDAP_URL` 才能改,有設就是環境變數優先、頁面唯讀):
  - 誰能做:只有瀏覽器登入的伺服器管理員(`GET|POST /api/admin/auth/ldap`、`POST /api/admin/auth/ldap/test`);`omx_` token、角色憑證、OAuth 一律 403。
    因此第一次設定要先能用別的方式(evoleap)登入網頁。能改登入方式就能決定誰登入得進來,管理員帳號與瀏覽器 session 要照此保護。
  - **儲存與停用前重新確認操作者本人**(`core/service/reauth.go`;失敗不回 401,測試登入不需要):
    LDAP 帳號要輸入自己目前的密碼(`currentPassword`,目錄用別的欄位登入時加 `currentUsername`),向**目前生效**的目錄驗證,
    頻率限制與帳號失敗鎖定和網頁登入同一份,另按使用者計連續失敗次數;密碼不儲存、不寫紀錄。
    evoleap 帳號沒有可在這裡驗證的密碼,改要求**剛登入**(10 分鐘內;超過就登出重新登入)。
    目錄連不上或存的設定壞掉時 LDAP 帳號不能改,走下面的救援方式。
  - 存「啟用」前要用送出的設定試登入成功,而且那個帳號之後是伺服器管理員;停用前要有另一位用 evoleap 登入過的伺服器管理員。
    `OMIXOR_GITLAB_LINK_LDAP` 開著時不能停用,也要用服務帳號搜尋。
  - 儲存立刻生效、不用重開(server 只支援單一實例);LDAP 帳號的網頁 session 會撤銷,要重新登入。CLI 的 `omx_` token 不會撤銷。
  - 服務帳號密碼用 `OMIXOR_SECRET_KEY` 加密存(沒設金鑰就存不了),只寫不讀;網址、TLS 設定、服務帳號 DN 改了要重新輸入。
    CA 憑證貼 PEM 內容(網頁不能指定伺服器上的檔案路徑)。稽核動作 `auth.ldap.settings.save`、`auth.ldap.settings.test`。
- **救援**(網頁設定把自己鎖在外面,或目錄掛了):在主機上設 `OMIXOR_LDAP_URL` 與其他 `OMIXOR_LDAP_*`(含 `OMIXOR_LDAP_ADMINS`)後重開,
  環境變數優先、存下的設定不看;或用 evoleap 登入網頁修正(要剛登入)。存下的設定壞掉(解不開密碼、金鑰換了、內容不對)不會讓伺服器啟動失敗:
  LDAP 登入當作沒啟用,啟動紀錄有警告,網頁顯示原因。
- 停用使用者(`POST /api/admin/users/disable` 或設定 › 帳號)時,這個人的 `omx_` token(CLI、App)、瀏覽器 session、未用的配對碼與 OAuth 授權全部撤銷;重新啟用不會復活,要重新登入。已簽出的角色憑證跟著任務,不在此列(最長到憑證到期)。
**OAuth(Claude 自訂 connector 連 MCP;預設唯讀,可選受限寫入)**:設了 `OMIXOR_PUBLIC_URL` 才啟用(issuer、resource 都由它推導;沒設就不掛這些路由)。程式在 `../core/oauth`(HTTP)、`../core/service/oauth.go`(規則)、`../core/store/pg_oauth.go`(`omixor_oauth_clients`、`omixor_oauth_tokens`)。

路由(`<網址>` = `OMIXOR_PUBLIC_URL`):

| 路由 | 說明 |
|---|---|
| `GET /.well-known/oauth-protected-resource/mcp/org/{org}`(備援 `/.well-known/oauth-protected-resource`) | RFC 9728:`resource` = `<網址>/mcp/org/{org}`,`authorization_servers` = `[<網址>/oauth]`,`scopes_supported` = `[mcp:read]` |
| `GET /.well-known/oauth-authorization-server/oauth`、`GET /oauth/.well-known/openid-configuration` | RFC 8414:issuer `<網址>/oauth`、PKCE 只有 S256、公開用戶端(`token_endpoint_auth_method=none`)、`authorization_code` + `refresh_token` |
| `POST /oauth/register` | RFC 7591 動態註冊(JSON、≤16 KB)。`redirect_uris` 只收 `https://claude.ai/api/mcp/auth_callback`、`https://claude.com/api/mcp/auth_callback`、`claude://claude.ai/mcp-auth-callback/sdk`(桌面版 / Agent SDK,只收完全相同的字串)、本機 `http://127.0.0.1\|localhost[:埠]/callback`;用戶端上限 200(滿了先淘汰「註冊超過 1 小時、沒人完成授權」的,仍滿 429);每個來源每分鐘 5 次、全服務 30 次 |
| `GET /oauth/authorize` | 同意畫面(中文、手機版、深色模式):要有註冊過的 `client_id`、完全相同的 `redirect_uri`、`code_challenge` + `S256`、`resource` = 該組織的 MCP 網址;每次載入一個 CSRF token(只存雜湊,15 分鐘,用一次) |
| `POST /oauth/authorize` | 證明身分有兩種:**「用 evoleap 登入並允許」(主要;表單 `via=evoleap`)**,或輸入**配對碼**(備援,收在「改用配對碼」;已登入的 omixor「手機配對」產生;規則同 `ClaimPairCode`:5 分鐘、一次性、只存雜湊,但**不發登入 token**)。配對碼成功 303 導回 `redirect_uri?code=…&state=…`(授權碼 60 秒、用一次);配對碼錯一律同一句話,累計 10 次失敗全服務鎖 10 分鐘;帳號停用或不是該組織成員拒絕。evoleap 那條:重驗授權請求與 CSRF 後向 evoleap 登記回呼、設綁定瀏覽器的 cookie `omixor_oauth_evo`(HttpOnly、SameSite=Lax、Path=/oauth)並 303 到 evoleap 核准頁 |
| `GET /oauth/evoleap/callback` | evoleap 核准後導回(`?id=&code=`):核對 cookie 綁定密鑰、登入交易 10 分鐘單一用途,向 evoleap 換 token 對上 omixor 使用者後立刻撤銷該 token(成功失敗都撤銷),簽發授權碼並 303 導回客戶端;id 不認得、cookie 不對、逾時、重放一律同一個通用錯誤頁。沒有 evoleap(沒設 `EVOLEAP_URL`)或 `OMIXOR_OAUTH_EVOLEAP_LOGIN=false` 時同意畫面只有配對碼。`OMIXOR_EVOLEAP_CONSOLE` 可指定核准頁網址(預設同 evoleap 網址) |
| `POST /oauth/token` | 只收 `application/x-www-form-urlencoded`(其他 415)。`authorization_code`(PKCE 常數時間比對、code 用一次、redirect_uri 與 resource 要相同;重用 code 會撤銷它換出的 token)、`refresh_token`(每次輪替,舊的重用 → `invalid_grant` 並撤銷整個家族)。access token `omo_…` 600 秒、refresh 30 天,scope 只有 `mcp:read` |
| `GET /oauth/consent.css` | 同意畫面樣式(CSP 不允許行內樣式) |

- 同意畫面的 CSP:`default-src 'self'; frame-ancestors 'none'; form-action 'self' <redirect_uri 的來源>`。多出的來源是因為 Chrome 連「送出表單後的 3xx 導向」都檢查 `form-action`,只寫 `'self'` 會把導回 Claude 擋掉。
- **唯讀**(兩層):(1) `/mcp/org/{org}`:OAuth 身分只列 `model.CoreTools` 裡 `ReadOnly: true` 的工具(`orgs`、`issues`、`agents`、`agent_tasks`、`projects`、`cabinet`、`docs`、`chain`、`channels`、`incidents`、`activity`、`issue_decisions`、`issue_items`、`flowchart_render`),
  `flowchart_render` 的 `save` 參數會被拒絕;呼叫其他工具回「此連線是唯讀授權」。(2) `Service.Authenticate` 看到 `omo_` 一律 403,所以 `/api/*`、`/mcp/worker/{org}` 都不收。`omx_` 使用者 token 的行為完全不變。
- 統一入口 `/mcp` 也收 OAuth(帳號層級、唯讀):resource = `<網址>/mcp`(metadata 在 `/.well-known/oauth-protected-resource/mcp`),同意畫面不選組織(說明「你帳號能存取的所有組織」),token 的 org 欄位為空、組織由每次呼叫的 `org` 與即時成員資格決定;綁定嚴格(`/mcp` 與 `/mcp/org/{org}` 的 token 不能互用);只開放唯讀工具。見 omixor 文件櫃 DOC-35《docs/authorization.md》 §0.5。
- **OAuth 寫入(scope `mcp:write`,預設關閉)**:客戶端要求 `mcp:write` 時同意畫面才出現「唯讀(預設)/ 讀寫」選項(讀寫要使用者主動選;伺服器驗證,不信表單送來超出請求的 scope;CSRF 綁定這一次請求);授予的 scope ≤ 請求 ∩ 使用者選擇,不會自動升級,refresh 不能升級(超出 → `invalid_scope`)。讀寫 token 多開放 `model.OAuthWriteTools` 那組協作寫入(`issue_create`、`issue_update`、`issue_accept`、`issue_decision_add/answer/to_issue`、`issue_item_add/update/report/promote`、`doc_save`、`channel_create`、`channel_post`、`agent_task_report`、`activity_post`),其餘工具回英文 "This tool is not available over OAuth";**不是伺服器管理員**(`Principal.ServerAdmin()` 對 OAuth 寫入身分一律 false,以一般成員權限運作、授權表照舊檢查),不能領角色憑證、管理角色與組織結構、建立配對碼。`/mcp/org/{org}` 與 `/mcp` 行為一致,`omx_` 不變。稽核 `source = oauth`,`oauth.authorize` 帶 `scope`。目前沒有自助撤銷介面(退出組織、請管理員停用帳號,或等 token 到期)。見 omixor 文件櫃 DOC-35《docs/authorization.md》 §0.5。
- `/mcp/org/{org}` 沒帶 token:401,`WWW-Authenticate: Bearer realm="omixor", resource_metadata="<網址>/.well-known/oauth-protected-resource/mcp/org/{org}"`;OAuth token 過期、撤銷或不是這個組織的:再加 `error="invalid_token"`。
- **MCP Apps**:管理端點的 `flowchart_render`、`issue_items` 在 tools/list 帶 `_meta.ui.resourceUri`(`ui://omixor/flowchart`、`ui://omixor/items`),`resources/list`、`resources/read` 回 `text/html;profile=mcp-app`。
  畫面是 `../core/mcp/ui/*.html`(手寫、自包含、不載入外部來源,`go:embed`,Go 編譯不需要 node);協定的 View 端不靠 `@modelcontextprotocol/ext-apps`,直接手寫,已用 `tools/mcp-apps-pilot/harness`(真正的 AppBridge)驗證過能初始化、收結果、回報高度、切換深淺色。要改畫面就直接改 HTML(兩個檔的 COMMON 區塊要一致,`TestUIViewsCommonBlock`)。
- 在 Claude 設定:自訂 connector 網址 `<網址>/mcp/org/<組織 id>`,驗證選自動註冊(不填 client id);跳出同意畫面後按「用 evoleap 登入並允許」(瀏覽器登入);沒有 evoleap 的伺服器改輸入在 omixor「手機配對」產生的配對碼。

部署:`.github/workflows/deploy-server.yml`(`core/**`、`server/**` 或 `site/**` 有變動就部署)。
測試:`.github/workflows/test.yml`(每次 push 與 pull_request,core/server/web 各跑 `go build`、`go vet`、`go test`)。

**目前只支援單一實例**:雲端部署必須維持 `--max-instances=1`(`deploy-server.yml` 已設定,不要拿掉)。
部分「先讀再改」的保護(讀出資料、檢查、再寫回)只靠程式內的鎖,只在單一程式內有效;
開多個實例時,兩個實例同時改同一個組織的資料可能互相覆蓋。要等 store 提供組織鎖與交易之後才能多實例。

## server 操作畫面(/console/)

在 `/console/` 提供瀏覽器版的操作畫面:就是 `../web` 那一套 React 畫面,`Dockerfile` 在 node 階段建好、複製到映像的 `/ui`。
**預設關閉**:映像不設 `OMIXOR_UI_DIR`,沒開時沒有 `/console`、沒有 `/api/auth/web/*`、REST 只收 Bearer,行為和沒有這個功能時完全相同。程式在 `webui.go`(靜態檔)、`webauth.go`(登入與 cookie 限制)、`webthrottle.go`(限頻)。

**啟用**:`OMIXOR_UI_DIR=/ui` **且** `OMIXOR_PUBLIC_URL=<對外網址>`(登入回呼網址與 cookie 的 Secure 由它決定)。只設 `OMIXOR_UI_DIR` 不會啟用,啟動 log 會說明原因(沒設 `OMIXOR_PUBLIC_URL`、讀不到資料夾、沒有 `index.html` 都一樣只記 log、不讓伺服器啟動失敗)。
畫面檔在掛載時讀進記憶體;`/console` 轉址到 `/console/`,沒有副檔名的路徑回 `index.html`(深連結),`assets/` 帶雜湊、長快取。回應帶 CSP(`script-src 'self'`,建置輸出有 `docframe-script.js` 時再加它的雜湊,只放行文件範本 iframe 那一段固定的 script;`frame-ancestors 'none'`)、`X-Frame-Options: DENY`、`nosniff`,https 時加 HSTS。

**登入**:evoleap 網頁登入(`GET /api/auth/web/evoleap/start` → evoleap 核准 → `/api/auth/web/evoleap/callback`)與 LDAP 帳號密碼(`POST /api/auth/web/login {username, password}`,伺服器有啟用 LDAP 才有);`GET /api/auth/web/status` 的 `methods` 列出開了哪些(GitLab 登入目前沒有網頁入口)。
LDAP 網頁登入的身分規則和 `POST /api/auth/ldap` 相同(含第一次登入建成一般使用者、管理員名單、停用不能登入),帳號失敗鎖定是同一份;每來源與整體限額和 evoleap 網頁登入同一種(密碼正確不佔名額、保留部分給沒打錯過的來源),和 REST 分開計。要 CSRF 標頭與同源,回應不含 token。
有服務帳號時,LDAP 的 web session 每 10 分鐘向目錄重新確認:停用、不存在、移出群組 → 撤銷;目錄故障 → 回 503(不撤銷);只用 DN 範本 bind 的設定查不了,靠 session 的 12 小時到期。
成功後發 web session:cookie `omx_session`,HttpOnly、SameSite=Strict、Path=`/api`,**12 小時**;登入中的一次性綁定 cookie `omx_web_login`(SameSite=Lax、10 分鐘)。https 時兩個 cookie 都加 `__Host-` 前綴(Path=/、Secure、不帶 Domain);本機 http 開發沒有前綴。`POST /api/auth/web/logout` 撤銷 session。

**瀏覽器 session 的安全模型**(比使用者自己的 `omx_` token 窄;目的是畫面萬一有 XSS 時的上限):

| 規則 | 內容 |
|---|---|
| 路由白名單 | cookie 只能用 `webRoutes` 列的核心路由,其餘一律 403(預設拒絕);畫面要用新路由才加 |
| 伺服器管理員降級 | 在瀏覽器裡當一般成員(只看得到自己是成員的組織、沒有跨組織權限);**唯一例外**是建立組織(`POST /api/orgs`),保留真實角色由核心判斷,建立者加成該組織管理員 |
| CSRF | cookie 的寫入要帶 `X-Omixor-CSRF: 1`,有 `Origin` 時主機要和 `Host` 相同 |
| 限頻 | 每個使用者每分鐘 6 次、全部使用者合計每分鐘 60 次(固定視窗、記憶體內):組織憑證的設定、刪除、重新驗證三條路由合計;建立組織另外一組;伺服器管理員的寫入(停用使用者、撤銷授權、系統層功能開關、LDAP 連線測試、LDAP 設定的儲存與測試)又一組,每人 30 次、合計 90 次。超過回 429。`omx_` token 不受限(不走 cookie) |
| 回應 | cookie 認證的回應 `Cache-Control: no-store`;子項領取(`…/items/{itemId}/claim`)的回應拿掉角色憑證 |
| 不能當 Bearer | web session 的 token 當 `Authorization: Bearer` 一律拒絕(畫面沒啟用時也一樣);MCP 端點本來就不收 |
| 附件圖片 | `GET /api/web/orgs/{org}/attachments/{id}`(`<img>` 用,只收 cookie,權限同核心的附件),回應 `Content-Security-Policy: default-src 'none'; sandbox`、`private, no-store` |

組織隔離與受限專案由核心 service 層判斷,server 不另外過濾。

**畫面有哪些頁面**(`webCapabilities`,`/api/auth/web/status` 回給畫面,畫面照它隱藏沒有後端的部分;組織的功能開關另外生效):

| 區塊 | 分頁 |
|---|---|
| 開發進度 | 看板、Issue、待決定、Repositories |
| 基礎設施 | GCP(只有這一頁) |
| 文件櫃、訊息頻道 | 全部 |
| 事件 | 清單、統計(沒有值班) |
| AI 自動化 | 虛擬角色、派發(手動排隊)、需要處理、組織鏈 |
| 設定 | 程式碼倉庫、成員、組織(切換、改外觀;建立限伺服器管理員)、功能(組織層開關)、整合(只有 MCP 位址) |
| 只給伺服器管理員 | 系統(系統層功能開關)、設定 › 帳號(停用/啟用、撤銷 MCP 授權)、設定 › 認證(登入方式狀態、LDAP 連線測試、LDAP 登入設定)、設定 › 稽核紀錄 |

專案的成員與倉庫連結在文件櫃的專案選單(成員:組織管理員或專案管理員可改;連結:組織管理員);受限專案的開關在新增 / 修改專案的視窗(組織管理員)。

evoleap、GitLab 由啟動時的環境變數決定;LDAP 可以在畫面設定(見上面「LDAP / Active Directory 登入」)。連線測試不收任何輸入,只測目前生效的 LDAP,失敗只回固定句子(原因進伺服器紀錄)。

**伺服器管理員專用路由**(`serverAdminPatterns`):瀏覽器裡的伺服器管理員通常當一般成員,例外是建立組織和這幾條——只放行伺服器管理員(其他人 403),保留真正的角色:
`GET /api/admin/audit`、`GET /api/admin/users`、`POST /api/admin/users/disable`、`POST /api/admin/users/oauth-revoke`、`GET|POST /api/system/features`、`GET /api/admin/auth`、`POST /api/admin/auth/test`、`GET|POST /api/admin/auth/ldap`、`POST /api/admin/auth/ldap/test`(後三條另外只收瀏覽器登入)。

**瀏覽器刻意沒有的功能**(要用請改用 CLI 或 `omx_` token):

- 憑證領取與配對:產生配對碼、上面列的以外的 `/api/admin/*`(新增帳號、改伺服器角色、列出與撤銷 token)、角色憑證與領取驗證碼的路由(`agent-tasks/claim*`、`{id}/claim`、`worker/*`、`release`、`report`、`agents-import`、`agents/{id}/tools`)。
- 刪除組織(`PUT /api/orgs/{org}` 改外觀有,刪除沒有)。
- 文件櫃的 import 與局部讀寫(`read`、`edit`)、頻道 inbox、事件 import。
- runner(自動執行)的執行與角色設定:不在 server 裡,網頁只看它回報的紀錄、下暫停 / 停止 / 恢復 / 啟動(後兩個只有那台的擁有者),見下面「runner」。
- 連線、AI、團隊、外部整合清單(舊 console 的頁面)、事件值班、AI 自動化的流程、紀錄、成效、待核准:沒有後端,畫面不顯示。

**XSS 的上限**(假設畫面被注入腳本;腳本只能發同源請求,瀏覽器 session 的 cookie 是 HttpOnly,拿不到 token 本身,而且 session 不能當 Bearer 帶出去用):

| 範圍 | 能做的 | 不能做的 |
|---|---|---|
| 一般成員 | 白名單內該成員本來就能做的事:讀寫自己組織的 Issue、文件、頻道訊息、待決定、事件,讀整合資料(PR、Actions、Cloud Run、日誌,輸出已遮機密) | 別的組織(核心擋 403)、受限專案內容 |
| 組織管理員 | 再加:成員與角色變更、組織層功能開關、組織外觀、專案、組織鏈、文件櫃結構、虛擬角色與任務管理、**覆寫或刪除**組織的整合憑證與設定(每分鐘有上限) | 讀回任何已存的憑證(write-only);對外領取角色憑證 |
| 伺服器管理員 | 同一般成員(降級),加上**建立組織**、讀整台的稽核紀錄與使用者清單、停用/啟用使用者、撤銷別人的 OAuth 授權、改系統層功能開關(寫入每分鐘有上限) | 新增帳號、改伺服器角色、管 token、刪組織、跨組織讀寫內容 |
| 憑證 | 能設定新的 token(要先通過平台驗證才存);用「驗證」路由會連到平台,所以限頻 | 取得 token 明文、產生長期 token(配對碼路由不開) |

## 匯入舊 console 的資料

console 併入 server 後,舊 console 自己存的資料(不在核心資料表裡的)用維運指令匯入。不會在啟動時自動匯入;用和啟動伺服器相同的環境變數(`OMIXOR_DATABASE_URL`、`OMIXOR_SECRET_KEY`、`OMIXOR_GCP_PROJECTS` 等)執行:

```sh
# console 有設 OMIXOR_DATABASE_URL(資料庫模式):server 連同一個資料庫
omixor-server import-console -as admin@example.com -from-db -dry-run
# console 沒設(檔案模式):指到它的資料夾(macOS 預設 ~/Library/Application Support/omixor-console;舊 console 用 OMIXOR_CONSOLE_DATA_DIR 改過的話指到那裡)
omixor-server import-console -as admin@example.com -from-dir <資料夾> -voice-org <組織> -dry-run
```

看過試跑報告後拿掉 `-dry-run`。先備份資料庫:指令(含試跑)和啟動伺服器一樣會先套用資料庫遷移。

- `-as`:server 上既有、沒停用的使用者(先登入過一次);只匯入他是管理員的組織。伺服器管理員匯入時保留原作者;組織管理員只能署名本組織的成員與角色,其他記成舊署名。
- `-org <組織>`:只匯入一個組織。組織要先在 server 上建好(不自動建立)。
- `-voice-org <組織>`:舊 console 的旁白工作與設定整台只有一份,要指定給哪個組織;沒指定就不匯入。

| 舊資料 | 匯入成 |
|---|---|
| `orgs/<組織>/facebook.json` | 草稿(含已排程、已發佈的紀錄,排程不會重發)、Graph 版本、管理中的專頁。草稿的圖片不搬,報告會列出 |
| `voice-jobs.json` | 只有已結束的工作,當歷史(`nothingToDo`、`canceled` → `cancelled`)。沒有檔案內容,所以沒有 diff;沒做完的要重新送出 |
| `voice-settings.json` | 試聽 bucket、發佈網址。旁白專案路徑與查詢間隔要在本機 voice-agent 設定 |
| `orgs/<組織>/visitors.json` | 訪客統計的網址與名稱(網址取自舊連線 `connections.json`) |
| `orgs/<組織>/github.json`、`gitlab.json`、`gcp.json` | 追蹤清單(同各自的「第一次匯入」API)。GCP 專案現在不能用(沒有服務帳號金鑰、也不在 `OMIXOR_GCP_PROJECTS`)時整筆不匯入,設好後重跑 |
| `orgs/<組織>/org-chain.json` | 組織鏈(鏈上的人要已經是成員、角色要已經匯入,否則整份不匯入;不會自動加成員) |
| `orgs/<組織>/channels.json` | 訊息頻道、訊息、已讀(不發通知;綁定的 Issue 不在 server 上就不綁,不在的角色記成舊署名) |
| `omixor_files`、`orgs/<組織>/attachments/` | 附件(id 不變) |

虛擬角色與 Issue 先匯入(見下面的第一次匯入),再執行本指令,組織鏈與頻道才接得上。組織已經存過的設定、組織鏈與頻道不覆蓋。可以重跑,匯入過的草稿、工作、附件不會重複;匯入後在 server 上刪掉的,重跑會再匯入。來源只讀,不改不刪。沒編進這個發行組合的模組,它的資料只在報告列出。

不匯入(報告會列出):

- 權杖、密碼、client secret(`omixor_secrets` 或系統鑰匙圈):在各組織的整合設定重新輸入;登入 session:重新登入。
- 舊動態牆(`omixor_activity`):不匯入(server 的動態由自己的稽核紀錄組成,見下面「動態牆與即時更新」),表原樣留著。
- 範例資料的變更(`omixor_state`):server 沒有對應的地方,表原樣留著。
- 連線清單(`connections.json`)、目前組織(`orgs.json`)、自動執行設定與紀錄(`agent-runner.json`、`agent-run-logs.json`)。
- 網頁登入設定(`auth.json`):改用 server 的環境變數(見 `docs/configuration.md`)。
- 資料夾裡的 Issue、角色任務、文件櫃、事件 JSON:用既有的第一次匯入(`omixor issues import`、`omixor agents import`、`POST /api/orgs/{org}/cabinet/import`、`…/incidents/import`)。

## 組織整合憑證(GitHub、GitLab、GCP)

組織管理員為自己的組織設定讀 GitHub、GitLab、GCP 用的憑證(`../core/modules/integrations`,選用模組,見上面「選用模組」)。可以貼 token / 服務帳戶金鑰,或用下面的「使用 GitHub / GitLab / Google 登入」:

- **write-only**:token(GitHub、GitLab 的 PAT)或 GCP 服務帳戶 JSON 送出後,沒有任何路由讀得回來;`GET …/integrations/credentials` 只回狀態(`kind`、`method`、`configured`、`account`、`hint`、`scopes`、`checkedAt`、`checkError`、`updatedAt`)。token 太短時不給「最後 4 碼」提示。
- 設定前先向平台驗證,驗證不過不存(400);請求 body 上限 32 KiB(413)。稽核只記 kind、method、帳號,不記憑證。
- 只有 `omx_` 使用者 token 與瀏覽器 session 的組織管理員能設定;角色憑證不行,OAuth 連線(包含 Claude 的 connector)就算有寫入授權也不行。
- 加密:AES-256-GCM,金鑰是 `OMIXOR_SECRET_KEY`;密文是 `secretbox` v2 格式,**綁組織與種類**(搬到別的組織或種類解不開)。沒設金鑰時伺服器照常啟動(只記警告),但這些憑證存不進去(503),**不會退回明文**。
- 金鑰輪替:新金鑰設成 `OMIXOR_SECRET_KEY`、舊金鑰放進 `OMIXOR_SECRET_KEYS_OLD`(逗號分隔),執行 `omixor-server secrets reseal` 把所有組織憑證與網頁存的 LDAP 服務帳號密碼換成新金鑰;結束碼 0 全部成功、1 有失敗(列出「組織/種類」,不印憑證)、2 用法或設定錯誤;確認沒有失敗後才拿掉舊金鑰。最小發行組合(`omixor_minimal`)也有這個子命令(憑證機制在核心的 `orgcreds`,不依賴整合模組);沒有登記種類的列也會一併重新加密。

REST 路由(`/api/orgs/{org}/integrations/…`;kind 是 `github`、`gitlab`、`gcp`):

| 路由 | 權限 | 說明 |
|---|---|---|
| `GET credentials` | 成員 | 三種平台與三種 OAuth 應用程式的憑證狀態(瀏覽器授權另有帳號與 `needsReauth`) |
| `POST credentials/{kind}`、`…/delete`、`…/test` | 組織管理員 | 設定(先驗證)、刪除、重新驗證 |
| `GET/POST github`、`gitlab`、`gcp/settings`;`POST …/import` | 讀:成員;改:組織管理員 | 組織追蹤的 repo、GitLab 網址與專案、GCP 專案與區域;import 是第一次匯入舊設定 |
| `GET github/overview`、`github/runs`、`github/runs/{id}/jobs`、`github/jobs/{id}/log`、`github/pull` | 成員 | PR、Actions 執行、job log(最後幾行,已遮機密) |
| `GET gitlab/overview`、`gitlab/pipelines/{id}/jobs`、`gitlab/jobs/{id}/log`、`gitlab/mr` | 成員 | MR、Pipeline、job 紀錄 |
| `GET gcp/overview`、`revisions`、`executions`、`logs`、`metrics` | 成員 | Cloud Run 服務與 Job、日誌、請求量與延遲 |

全部唯讀(設定與憑證除外)、限於組織:repo 與 GitLab 專案只能是組織**追蹤清單裡**的(不在清單 403),GCP 只能讀組織設定的專案與服務。資料快取約一分鐘,`refresh` 同一組織最快每 10 秒一次;上游限流時回舊資料並標 `rateLimited`。

**MCP 工具**(同一份讀取器與快取;`/mcp`、`/mcp/org/{org}` 的人類連線與 OAuth 唯讀授權都能用,全部標唯讀;角色端點不掛):

| 工具 | 功能開關 | 用途 |
|---|---|---|
| `github`、`github_runs`、`github_run`、`github_pull` | `development.repos` | 追蹤的 repo 概況、Actions 紀錄、單次執行(可附失敗 job 的 log)、PR 詳情 |
| `gitlab`、`gitlab_jobs`、`gitlab_job_log`、`gitlab_mr` | `development.repos` | 追蹤的專案概況、Pipeline 的 jobs、job log、MR 詳情 |
| `gcp`、`gcp_logs`、`gcp_metrics` | `infrastructure.gcp` | Cloud Run 服務與 Job 狀態、日誌、請求量與延遲 |

**維運環境變數**(完整說明與預設見 [`../docs/configuration.md`](../docs/configuration.md),不在這裡重複):

- `OMIXOR_GCP_PROJECTS`:組織可以用「伺服器的 Cloud Run 執行身分(ADC)」讀哪些 GCP 專案的允許清單,格式 `組織=專案1,專案2;組織=專案3`(例如 `acme=acme-prod,acme-stg;beta=beta-prod`)。格式不對(缺 `=`、專案 id 不合格、組織重複)伺服器拒絕啟動;組織管理員只能從清單裡選專案。組織自己設了 GCP 服務帳戶金鑰時不看這份清單。
- `OMIXOR_INTEGRATION_ALLOWED_HOSTS`:整合允許連到「解析成內網位址」的主機名稱(逗號分隔,只寫主機名稱);預設整合只能連公開位址(防 SSRF)。`OMIXOR_GITLAB_URL` 的主機自動算在內。只放行名稱,不放行網段。
- `OMIXOR_GITLAB_CA_FILE`:自建 GitLab 用內部 CA 時,整合信任的 CA 憑證檔(PEM,加在系統信任清單之外,沒有略過驗證的選項);不存在或不是 PEM 拒絕啟動。和登入用的 `OMIXOR_GITLAB_CA_CERT` 各自獨立。
- `OMIXOR_SECRET_KEY`、`OMIXOR_SECRET_KEYS_OLD`:見上面「組織整合憑證」。

## 組織整合:使用 GitHub / GitLab / Google 登入

除了貼 PAT 或服務帳戶金鑰,組織管理員可以在網頁畫面用瀏覽器授權(GitHub、GitLab:設定 › 程式碼倉庫;Google:伺服器與服務 › GCP)。兩種方式存同一個憑證(`github`、`gitlab`、`gcp`;method 分別是 `pat` / `service_account` 與 `oauth`),切換時整份取代,舊的瀏覽器授權會向平台撤銷。

**授權之後,組織成員(含他們的 MCP 連線)在 omixor 看到的就是授權帳號看得到的內容**(限組織追蹤清單裡的 repo、專案;GCP 是組織設定的專案),請用適當的帳號授權。

伺服器:要能用網頁畫面,`OMIXOR_PUBLIC_URL` 是 https(本機位址可用 http)、`OMIXOR_SECRET_KEY` 有設。自建 GitLab 在內網或用內部 CA 時照樣要 `OMIXOR_INTEGRATION_ALLOWED_HOSTS`、`OMIXOR_GITLAB_CA_FILE`。

應用程式由各組織自己註冊;client id 與 secret 在畫面的「登入用的應用程式」輸入(憑證種類 `github_app`、`gitlab_app`、`gcp_app`,加密、讀不回來)。設定、移除這三種憑證,以及開始與完成授權,**只有網頁登入的組織管理員**能做(`omx_` token、OAuth 連線、角色憑證一律 403)。

| 平台 | 回呼網址(callback URL) |
|---|---|
| GitHub | `<OMIXOR_PUBLIC_URL>/api/integrations/github/oauth/callback` |
| GitLab | `<OMIXOR_PUBLIC_URL>/api/integrations/gitlab/oauth/callback` |
| Google | `<OMIXOR_PUBLIC_URL>/api/integrations/gcp/oauth/callback` |

**GitHub**:註冊 **GitHub App**,不是 OAuth App(OAuth App 要讀私有 repo 得拿可寫入的 `repo` scope;client id 不是 `Iv` 開頭的不收)。

1. Settings › Developer settings › GitHub Apps › New GitHub App。Callback URL 填上表;「Request user authorization (OAuth) during installation」不用勾;Webhook 的 Active 取消。
2. Repository permissions 只開 **Actions、Checks、Pull requests:Read-only**(Metadata:Read-only 自動帶上);Organization、Account permissions 都不要開。
3. 「Expire user authorization tokens」保持開啟(沒有期限的權杖不收)。
4. 產生 client secret;Install App 安裝到要讀的 repo。
5. 授權時會檢查授權帳號可存取的安裝:沒有任何安裝、或任何一項權限不是 read,都不收。

**GitLab**(gitlab.com 或自建):User / Group / Admin 的 Applications 新增:Redirect URI 填上表、勾 **Confidential**、scope 只勾 **`read_api`**。畫面上的應用程式要填這台 GitLab 的網址(空白 = https://gitlab.com),必須和組織設定的 GitLab 伺服器網址相同;權杖與 client secret 只送到這一台,組織網址改到別台後授權就不能用(改回來即恢復)。

**Google**:Google Cloud Console › APIs & Services:啟用 Cloud Run Admin、Cloud Logging、Cloud Monitoring API;OAuth consent screen 加 scope `openid`、`email`、`https://www.googleapis.com/auth/cloud-platform.read-only`;Credentials 建 OAuth client(類型 Web application),Authorized redirect URIs 填上表。授權帳號要有該專案的檢視權限(例如 Viewer,或 Cloud Run Viewer + Logs Viewer + Monitoring Viewer)。注意 External 而且還在 Testing 的應用程式,Google 的 refresh token 7 天就失效;Workspace 內部使用請選 Internal,對外使用要通過 Google 的 scope 驗證。

**權杖**:

- access token 與 refresh token 加密存放;access token 快過期(5 分鐘內)時在讀取當下換新。同一組織同一平台一次只有一個在換(GitHub、GitLab 的 refresh token 用一次就換),這個保證只在單一伺服器程式內(server 只支援單一實例)。
- 平台明確拒絕(`invalid_grant` / `bad_refresh_token`)、refresh token 過期、應用程式換了 client id:丟掉權杖,狀態顯示「需要重新授權」(`needsReauth`)。連不上、5xx、限流不影響授權。
- 「重新驗證」會強制換新一次並重查帳號與權限。
- 中斷連線 = 移除憑證:刪掉存著的權杖並向平台撤銷(GitHub 撤銷整個授權、GitLab 撤銷權杖、Google 撤銷整個授權)。撤銷失敗(例如應用程式憑證已先移除)仍會刪除,稽核記 `revoked: false`,請到平台的授權清單手動撤銷。GitHub 與 Google 的撤銷是「這個帳號對這個應用程式」的全部授權:多個組織共用同一個應用程式、同一個帳號時會一起失效。刪除整個組織不會撤銷。

流程與安全規則見 `core/modules/integrations/oauth_*.go` 與 `core/connectflow`(state、瀏覽器綁定 cookie、一次性交易、PKCE,與 Meta 登入共用)。

## 粉絲專頁:使用 Meta 登入

外掛 facebook 的專頁權杖可以直接貼上,或由組織管理員在網頁畫面(AI 自動化 › 粉絲專頁)用 Meta 登入取得。兩種都存進同一個 `facebook` 憑證;Meta 登入會**整份取代**原本的權杖。

伺服器:要能用網頁畫面,而且 `OMIXOR_PUBLIC_URL` 是 https(本機位址可用 http)、`OMIXOR_SECRET_KEY` 有設。

Meta 這邊(developers.facebook.com):

1. 建立應用程式(類型 Business),加入 Facebook Login 產品。
2. Facebook Login › 設定:Client OAuth Login、Web OAuth Login、Use Strict Mode 打開;Valid OAuth Redirect URIs 填 `<OMIXOR_PUBLIC_URL>/api/integrations/facebook/oauth/callback`(畫面上也會顯示)。
3. 權限 `pages_show_list`、`pages_read_engagement`、`pages_manage_posts`、`read_insights`:只有應用程式的管理員、開發者、測試者要用時是 Standard Access,不用審查;給其他人用要通過 App Review(Advanced Access)並把應用程式切到 Live。
4. App settings › Advanced 的「Require App Secret」保持關閉(呼叫 Graph 不帶 `appsecret_proof`)。
5. App settings › Basic 的 App ID 與 App secret,在畫面的「Meta 應用程式」貼上 `{"appId":"…","appSecret":"…"}`(憑證種類 `facebook_app`,加密存放、讀不回來)。

之後按「使用 Meta 登入」,在 Meta 的對話框選要授權的專頁(最多 50 個),回到畫面按「完成連線」。流程與安全規則見 `core/modules/facebook/login.go`(state、cookie、一次性交易在 `core/connectflow`,和上面的瀏覽器授權共用)。

## 動態牆與即時更新

- **動態**(畫面「動態」頁;`GET /api/orgs/{org}/activity?before=&limit=`;MCP `activity`、`activity_post`):不另外存一份,讀取時由稽核紀錄組出來。只列 `core/service/activity_rules.go` 白名單裡的操作;提到的項目用呼叫者自己的清單方法查,看不到或已刪除的整筆不列;文字(含自由訊息)提到呼叫者看不到的受限專案內容也不列。讀寫都要組織成員,角色憑證不行;寫(`activity_post`)署名一律是本人,瀏覽器不開。
- **即時更新**(`GET /api/orgs/{org}/events`,SSE,見 `core/api/events.go`):只通知「有變更」,不帶內容,畫面收到後用平常的 API 重讀。版本戳記從資料庫讀,多實例(Cloud Run)可用;每一輪重新驗證身分與成員資格;一條連線 4 分鐘就關、瀏覽器自動重連(Cloud Run 請求逾時要大於它,預設 300 秒即可);每人 6 條、每實例 200 條,超過回 429。注意:開著畫面的分頁會佔住一個請求名額(Cloud Run 的 concurrency 要算進去)。連不上時畫面退回每 45 秒重讀。

## 圖表渲染

`POST /api/orgs/{org}/diagram/render`:`{kind: wireframe|flowchart|mermaid, spec}` → `{result: {svg, width, height, warnings}}`,描述有錯回 `{result: {error}}`(不是 HTTP 錯誤)。文件櫃顯示 ```` ```wireframe ````、```` ```flowchart ````、flowchart 語法的 ```` ```mermaid ```` 區塊用,和 MCP 的 `wireframe_render`、`flowchart_render` 同一套渲染器;純渲染、不讀寫資料。
要登入且是該組織成員;瀏覽器 session 可用(要 CSRF 標頭與同源)。上限:內容 256 KiB(413)、渲染 5 秒逾時、同時最多 4 個(滿了 429);沒有每人頻率限制。程式在 `../core/api/diagram.go`。畫面一律用 `<img src="data:image/svg+xml,…">` 顯示。

## runner

角色自動執行(`omixor-runner`)是**獨立軟體**(`../runner`,獨立的 Go module),跑在使用者自己的電腦上,只是 omixor server 的一個 REST 用戶端;server 不啟動它。見 [`../runner/README.md`](../runner/README.md)。

server 收它回報的狀態與執行紀錄(日誌尾段;收到後再遮一次機密、限長,每台最近 50 筆;那台可以在本機用 `omixor-runner config logs off` 關掉,關閉時只收摘要、畫面標示「日誌不上傳」),瀏覽器畫面在「AI 自動化 › 執行日誌」(規則見 `core/service/runners.go`):

- 看得到任務的成員看得到紀錄摘要;日誌項目與錯誤訊息只給 runner 的擁有者與組織管理員。
- 遠端控制只收瀏覽器登入,只能送動作與任務編號:暫停、停止由擁有者或組織管理員,一律可以;恢復、啟動(會讓那台開始執行)**只有擁有者**,而且那台電腦要在本機打開 `omixor-runner config remote on`(預設關)。

## omixor-mcp 用戶端工具

`cmd/omixor-mcp`(OAuth 用戶端在 `internal/mcpauth`):本機用戶端工具,連任何 omixor MCP 入口(omixor server 的 `/mcp`、`/mcp/org/{org}`、`/mcp/worker/{org}`,)。支援 HTTP + OAuth 的用戶端(例如 Claude Code)可以直接連,不需要它;它給只支援 stdio 的用戶端,以及任務通知頻道與執行者資料夾。不進 server 映像,自己編:

```sh
cd server && go build ./cmd/omixor-mcp      # 產生 ./omixor-mcp
```

```sh
omixor-mcp login --url https://<對外網址>/mcp [--no-browser]     # 授權碼 + PKCE,本機回呼
omixor-mcp login --worker --org <組織> --url https://<對外網址>/mcp   # 任務頻道用的執行者授權(/mcp/worker/{org})
omixor-mcp --url https://<對外網址>/mcp                           # stdio 轉接到統一入口
omixor-mcp --channel --org <組織> --url … [--agent 角色] [--interval 30s] [--auto]   # 任務通知頻道(Claude Code channels)
omixor-mcp --init-worker <資料夾> --org <組織> --url … [--agent 角色] [--repo <網址>]… [--no-subagent] [--force]
omixor-mcp logout [--worker --org <組織>] --url …
```

- 網址:`--url` 或 `OMIXOR_MCP_URL`(結尾是 `/mcp`);都沒有時預設連本機 omixor server 的預設連接埠 `http://127.0.0.1:8080/mcp`。連別台要明確給網址,且要和伺服器公告的完全相同(即 `OMIXOR_PUBLIC_URL`)。
- 沒有瀏覽器的機器:`--no-browser` 印出授權網址,在別台開啟、允許後,把轉到的 `http://127.0.0.1:…/callback?…` 整串貼回終端機。
- 登入資料在 `<OMIXOR_CONFIG_DIR 或 ~/.config/omixor>/mcp/`,只有本人可讀寫;access token 自動更新,30 天沒用要重新登入;多個行程共用以檔案鎖避免 refresh token 重複使用。
- `--init-worker` 產生 `.mcp.json`(註冊頻道與執行者端點,沒有任何 token)與 `CLAUDE.md`(長期授權),範本在 `../core/mcp/worker_template.go`。執行者授權的身分是登入的人(要是組織成員),只能用 `dispatch_*`。
- 測試:`mcpauth_e2e_test.go` 用真的 http 伺服器 + 假 evoleap 走完整登入、更新、執行者端點;`mcp_build_test.go` 確認它編得過。

## 本機守護服務 omixor-local

`cmd/omixor-local`(`local.go`、`local_run.go`、`standalone.go`):只聽 127.0.0.1 的 omixor,資料存在 PostgreSQL。

- **資料庫**:預設由守護服務自己啟動一個內建的 PostgreSQL 17(`embeddedpg.go`,用 `github.com/fergusstrange/embedded-postgres`):
  資料在 `<資料夾>/pgdata`、密碼在 `<資料夾>/pgpassword`、每次啟動解壓的程式在 `<資料夾>/pgruntime`(約 100 MB,可以刪,下次啟動會重建),
  只聽 127.0.0.1 的隨機埠,結束時乾淨關閉(上次沒關乾淨的孤兒 postgres 下次啟動會先被關掉)。
  **第一次啟動要連網下載 PostgreSQL 二進位檔**(約 10–60 MB,存在 `~/.embedded-postgres-go`,之後離線也能啟動),初始化加啟動約十幾秒。
  PostgreSQL 不能以 root / 系統管理員身分執行。windows/arm64 沒有現成的 PostgreSQL 二進位檔,請改用 windows/amd64 版本(ARM 上可模擬執行)或設 `OMIXOR_DATABASE_URL`。
  下載的二進位檔會用程式內寫死的 sha256 比對(`embeddedpg_pin.go`;快取檔每次啟動也比對,不符就重抓),升級 PostgreSQL 版本時要一起更新那張表。
  資料目錄保護:`pgdata` 有資料但 `PG_VERSION` 不見、讀不到或主版本和內建的不符時,**拒絕啟動**並說明處理方式(函式庫原本會直接清掉資料目錄重建);
  升 PostgreSQL 大版本需要自己先匯出/搬資料。
  設了 `OMIXOR_DATABASE_URL` 就直接連那個資料庫、不啟動內建的。
  以前的檔案版 store(`<資料夾>/store.json`)已經移除,**不會遷移,舊的 store.json 不會匯入**(程式不會刪它;啟動時若有 store.json 而且還沒有 pgdata 會印警告,不需要時請自行刪除)。
- **App 模式**:macOS App 本機模式在背景啟動(環境變數給 `OMIXOR_LOCAL_TOKEN`,每次換一把,隨機埠)。
- **瀏覽器登入**(操作畫面與 3D 辦公室):登入方式和 omixor-server 同一套環境變數與規則(`logins.go` 的 `setupLogins`),沒有免登入的模式。步驟:
  1. `cd web && OMIXOR_UI_BASE=/console/ npm run build`,啟動時設 `OMIXOR_UI_DIR=<repo>/web/dist`。
  2. 選登入方式:evoleap(預設開,`EVOLEAP_URL`;只收已加入的使用者,把 `OMIXOR_LOCAL_USER` 設成自己的 evoleap email 就是以本機使用者登入),或 LDAP(`OMIXOR_LDAP_*`,同下面 LDAP 一節;第一次登入建成一般使用者,要先用 CLI `omixor members add <email> --org <組織>` 加進組織)。
  3. 開啟動 log 印的 `<網址>/console/`(主機名要一致,例如都用 `127.0.0.1`);登入後 3D 辦公室在 `<網址>/api/orgs/<組織>/office/files/viewer/`(標題列有連結)。
- **獨立模式**:沒給 `OMIXOR_LOCAL_TOKEN` 或加 `-standalone`,可以直接執行(Windows 雙擊或命令列)。
  資料夾預設 `<使用者設定資料夾>/omixor/core`(Windows `%AppData%\omixor\core`,macOS `~/Library/Application Support/omixor/core`),
  位址預設 `127.0.0.1:8770`;token 第一次啟動產生、存在 `<資料夾>/credentials.json`(和 omixor CLI 的登入資料同格式),`-rotate-token` 換新的。
  `omixor-local -h` 看全部旗標。

```
OMIXOR_SERVER=http://127.0.0.1:8770 OMIXOR_CREDENTIALS=<資料夾>/credentials.json omixor orgs   # CLI 連獨立模式
server/scripts/build-local.sh   # 交叉編譯 windows/amd64(windows/arm64 會略過,見上)、darwin/arm64、darwin/amd64、linux/amd64 到 server/dist/
```
- **OAuth 組織管理員(scope `mcp:admin`,預設關閉)**:客戶端要求 `mcp:admin` 時同意畫面多出第三個單選鈕「組織管理員」(只有帳號層級 `/mcp` 授權;送出時使用者要是至少一個組織的管理員,否則被拒);授予後統一入口多開組織結構工具(角色、組織鏈、專案、文件櫃結構、事件),每次呼叫仍即時檢查呼叫者是該組織的管理員;不發角色憑證、不是伺服器管理員。metadata 的 `scopes_supported` 含 `mcp:admin`。

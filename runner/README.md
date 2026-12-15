# omixor-runner

角色自動執行:在**你自己的電腦**上,替開了「自動執行」的虛擬角色領取任務、啟動本機的 Claude Code(`claude -p`,用登入 CLI 的訂閱額度)以角色身分處理,做完回報。
這是獨立軟體(獨立的 Go module,`replace omixor-core => ../core`):omixor server 不啟動它;它只是 omixor server 的一個用戶端。

為什麼不放在 server:它會啟動本機 claude、把角色憑證寫進暫存檔,不適合跑在雲端。

## 登入與啟動

```sh
cd runner && go build -o omixor-runner ./cmd/omixor-runner

omixor-runner login --server https://你的-omixor-server   # 和 omixor CLI 同一套登入資料(已經 omixor login 過就不用再做)
                                                          # 伺服器用目錄帳號:加 --ldap(密碼隱藏輸入);自建 GitLab:加 --gitlab
omixor-runner config org <組織 id>                         # 要照看哪個組織
omixor-runner config agent narrator --auto on --workdir /path/to/project --allow-bash off
omixor-runner approve narrator                            # 有工作資料夾或 Bash 的角色:看過定義並核可
omixor-runner run                                          # 前景執行,Ctrl+C 結束
```

需要:`claude`(Claude Code CLI)已安裝並用訂閱帳號登入(在終端機執行 `claude`,再輸入 `/login`);找路徑的順序是 `OMIXOR_CLAUDE_BIN` > 常見安裝位置 > PATH。

## 網頁上看得到什麼、能做什麼

`run` 每 10 秒把狀態、各角色的設定與執行紀錄(日誌尾段,已遮蔽機密;可以關掉,見下面)回報給 server,網頁的「AI 自動化 › 執行日誌」看得到。
任務看不到的人看不到紀錄;日誌項目與錯誤訊息只有這台的擁有者(登入 runner 的人)與組織管理員看得到。舊版 server 沒有這個功能,runner 照常執行。

網頁的遠端控制:

| 指令 | 誰 | 條件 |
|---|---|---|
| 暫停(不再自動領取)、停止進行中的那筆 | 擁有者、組織管理員 | 一律可以 |
| 恢復、啟動指定任務(會讓這台開始執行) | **只有擁有者**(組織管理員也不行) | 這台要先在本機執行 `omixor-runner config remote on`(**預設關**) |

指令是誰下的由 server 檢查;runner 本機檢查有沒有 `config remote on`,啟動指定任務時另外比對網頁確認過的版本(見「開始一個等擁有者開始的任務」)。

注意:遠端控制不是讓這台開始工作的唯一途徑。開了 `autoRun` 的角色會自動領取排給它的任務:沒有工作資料夾與 `allowBash` 的角色是**任何人**派的都跑(只能用 omixor 的工具,但一樣用你的訂閱額度、以角色身分寫 omixor 的資料);
有工作資料夾或 `allowBash` 的角色只自動執行出自你的任務(下一節)。

## 能碰檔案的角色只自動執行擁有者的任務

角色在這台有工作資料夾或 `allowBash` 時,runner 只自動執行能證明**出自擁有者(登入 runner 的人)**的任務。其他的不領取(不會擋住別的執行者),
網頁與 `omixor-runner status` 標「等擁有者開始」,附派發者與原因。證明不了一律當作不是。

| 任務 | 自動執行 |
|---|---|
| 你自己派的(網頁、CLI、你的 MCP 連線) | 是(連結另外檢查,見下) |
| 你指派自己寫的 Issue 給角色 | 是 |
| 你的任務由你回覆、放棄領取、租約逾時退回 | 是 |
| 重新排隊、不附原因的放棄領取、只改狀態的回報(誰做的都一樣,沒有帶內容) | 不影響 |
| 別人派的:其他成員、組織管理員、伺服器管理員(代你署名也一樣) | 否 |
| 依組織鏈派工而邊上有自訂文字(文字是別人寫的,會進任務說明;預設的「任務」不算) | 否 |
| 角色建立的:委派、「檢視回報」、角色指派 Issue(即使來源任務是你的) | 否 |
| 別人回覆、附原因放棄領取,或寫過回報的備註、結果、連結 | 否(之後你再回覆也一樣) |
| 角色回報時寫了備註、結果或連結(含 runner 代寫的結果與失敗訊息) | 否(之後你再回覆也一樣) |
| 轉移過角色(誰轉的都一樣,含刪角色時轉移) | 否 |
| 匯入的、子項與模擬情境產生的、升級前就存在的、舊版 server 程式寫過的 | 否 |
| 連到的 Issue:有別人或角色寫的標題、內文、標籤、留言(含系統留言、任務完成貼回的結果),有子項,有別人寫過的決定紀錄(掛舊編號也算),由決定紀錄或子項轉成,升級前就存在 | 否 |
| 連到的決定(DEC-)、事件(INC-):只有你建立、處理與更新過(升級前就存在的不算);它指到的 Issue 也要符合上一列 | 是 |
| 連到的任務不是出自你的 | 否 |
| 連到頻道的任務(Mac app「提到你就回覆」建立的任務帶著別人的訊息,雖然署名是你) | 否(頻道訊息提及角色本身不會建立任務) |
| 例行任務(排程,或你按立刻執行) | 角色定義核可過、任務內容和目前的例行任務一樣才是 |

只改 Issue 的狀態、優先度、指派不算寫內容。角色寫過字的 Issue(常見:跑完一次之後)要再跑得手動開始。

### 核可角色定義

名稱、職責、指示與例行任務會進系統提示詞或任務內容,而組織管理員改得到。所以這些角色還要:

```sh
omixor-runner approve <角色>     # 印出目前的定義,回答 y 才記下它的版本(只存在這台)
```

定義和核可的版本不一樣(不管誰改的,你自己在網頁上改的也算)就停止自動執行這個角色,直到重新核可。文件櫃權限與例行任務的上次執行時間不算定義。

### 開始一個等擁有者開始的任務

- 網頁「執行日誌」那台電腦底下的「開始」(只有擁有者;那台要在線、`config remote on`)。確認框整份列出任務、連到的內容與角色定義(定義和那台核可的版本不一樣會標出),
  指令帶著這一份的版本:之後任何一部分改過,server 不收指令,或 runner 領到後放掉。
- 本機 `omixor-runner start <任務>`:印出內容,回答 y 後同意**這一次、這份內容**。執行中的 runner 下一輪領走(角色沒開自動執行、或網頁暫停中也一樣);
  任務、連到的內容或角色定義在那之後改過、或超過 24 小時就失效。

兩者都不需要先 `approve`(你確認的就是畫面上那份角色定義),也不會讓之後的任務自動執行。
「版本」涵蓋:任務的標題、說明、結果、備註、連結,以及連結一路指到的任務、Issue(標題、內文、標籤、留言、子項、決定)、決定、事件、頻道訊息。
超過 50 個物件或 512 KB 就算不出版本,能碰檔案的角色不能執行它。

### 能碰檔案的執行讀得到什麼

這些角色領取時向 server 要受限的角色憑證(MCP 角色端點與 REST 都一樣擋)。別人寫的文字換成固定的「Withheld」句子(筆數照舊):

- 擋:頻道訊息與提及、Issue 的標題、內文、標籤、留言、子項、決定紀錄、事件、同一個角色的其他任務。
- 放行:你(領取者)寫的留言、訊息與決定;只出自你的 Issue 與任務;以及領取當下這個任務涵蓋到、你看得到的文字(之後改過或新增的不放行)。
  角色自己這次寫的東西讀回來也可能是 Withheld。
- **沒有擋**:文件櫃的文件(`agent_context` 附的也是)、頻道清單的名稱與主題、組織鏈的文字、角色目前的設定、專案與角色名稱、commit 訊息、
  整合模組(GitHub、GCP 等)提供的資料、網址指到的網頁、工作資料夾裡的檔案。

### 保護的範圍與限制

- 判斷在 runner 本機,領取前判斷一次,領取後用領取回應再核一次(不過就放掉)。任務的來源由 server 提供:**惡意或被攻破的 server 不在範圍**(它能偽造來源)。舊版 server 不提供來源,這些角色的任務一律要手動開始。
- 舊版網頁或 server 的啟動指令沒帶版本時,能碰檔案的角色只啟動本來就能自動執行的任務。舊版 runner 不認得版本,照舊執行:兩邊都要更新。
- 版本在領取當下比對;執行開始後別人改的內容,受限的憑證讀不到,但上面「沒有擋」的那些照樣讀得到。
- 這是降低風險,不是沙箱:放行與沒擋的內容仍可能影響執行。系統提示詞要求把這些當資料,但那不是權限限制。工作資料夾與 `allowBash` 只給你願意承擔這個風險的角色。
- Mac app 的自動執行是另一套,沒有這些限制。

### 不上傳執行日誌

`omixor-runner config logs off`(**預設 on**)之後,回報的執行紀錄只有摘要(任務、時間、結果、模型、花費、呼叫次數):
時間線、文字摘錄、工具名稱與參數、錯誤訊息、MCP 狀態都不離開這台;server 與網頁標示「日誌不上傳」。只能在本機改,server 與網頁打不開。

- 任務本身的回報(`result`、`note`,可能含 Claude 的回覆或錯誤訊息)照常送出,角色自己寫的 Issue、留言、文件也一樣。
- 之前已經送到 server 的紀錄不會刪。關閉期間結束的紀錄之後打開也不補送;打開時正在跑的那筆會送出它的日誌尾段。
- 本機的日誌照常保存(`omixor-runner log`)。
- 舊版 server 不認得這個狀態:紀錄一樣不帶日誌,只是畫面不會標示。

網頁不能改指令路徑、工作資料夾、`allowBash`、權限或工具白名單。暫停只記在記憶體,重新執行 `run` 就解除。

### 從網頁看與改角色設定

網頁(「AI 自動化 › 執行日誌」裡那台電腦的「角色設定」)只接受瀏覽器登入:

| 誰 | 能做什麼 |
|---|---|
| 這台的擁有者 | 看各角色的設定;改 `autoRun`、`model`、`effort`、`timeoutMinutes`(這台要在本機 `config remote on`、而且在線) |
| 組織管理員(不是擁有者) | 只能看 |
| 其他成員 | 看不到 |

`workdir` 與 `allowBash` 在網頁上唯讀;回報時 `workdir` 的家目錄寫成 `~`,像機密的路徑片段會遮蔽。

把守在 runner 這端(server 的回應不可信):

- 沒有 `config remote on` 什麼都不套用。**打開它等於同意擁有者從網頁改上面四個欄位**(原本只有恢復、啟動)。
- 只套用那四個欄位,其他一律忽略;模型名稱(開頭必須是英數,不能變成另一個旗標)、推論強度、逾時範圍重新檢查。
- 有工作資料夾的角色,**自動執行只能在本機打開**(`config agent <角色> --auto on`),網頁只能關。自動執行是持續有效的授權:之後任何排給這個角色的任務都會不經人工地拿到檔案工具(`allowBash` 時還有 Bash)。
- 修改帶著提出時看到的設定版本;這之間在本機改過就不套用(網頁顯示「本機已改過」),不會蓋掉本機的修改,也不會一直重試。

修改跟著回報送達(約 10 秒),網頁顯示「等待套用 / 已套用 / 未套用」;一分鐘沒回覆就作廢。舊版 runner 不回報設定,網頁顯示需要更新;舊版 server 忽略設定。
在 runner 套用修改的同一瞬間用 `config agent` 改設定,後寫入的會蓋掉先寫的(兩個程序之間沒有鎖),改完可以用 `config` 確認。

## 指令

| 指令 | 作用 |
|---|---|
| `login [--server URL] [--gitlab\|--ldap]` | 登入 omixor server(轉給 omixor CLI 的登入,token 存在 `~/.config/omixor/credentials/`) |
| `config` | 看 runner 設定與各角色的自動執行設定 |
| `config org <組織>`、`config server <網址>`、`config endpoint <網址>` | 照看的組織;連哪台 server(預設用登入的那台);角色端點(預設 server 網址 + `/mcp/agent`) |
| `config remote on\|off` | 允許網頁讓這台開始執行、修改角色的自動執行/模型/推論強度/逾時(預設關) |
| `config logs on\|off` | 執行紀錄要不要附日誌送給 server(預設 on;見上面「不上傳執行日誌」) |
| `config agent <角色> [--auto on\|off] [--model M] [--effort E] [--workdir DIR] [--allow-bash on\|off] [--timeout 分鐘]` | 角色的自動執行設定;只改有給的欄位 |
| `approve <角色> [--yes]` | 核可角色目前的定義(見上) |
| `start <任務> [--yes]` | 開始一個等擁有者開始的任務,只這一次(見上) |
| `run [--org O] [--server URL] [--interval 15s]` | 前景執行:每 15 秒看待領取的任務,一次只跑一筆;同一台只能有一個 runner |
| `stop` | 通知正在執行的 runner 結束(進行中的任務回報 blocked) |
| `status` | runner 是否在跑、目前這筆、claude 與 server 狀態、角色設定、最近 5 筆 |
| `log [--task T-1 \| --run <runId>] [--json]` | 最近的執行紀錄,或一筆的完整日誌(工具呼叫與結果,已遮蔽機密) |

## 設定項(每個角色)

| 欄位 | 說明 |
|---|---|
| `autoRun`(`--auto`) | 開了才會自動領取;關著的角色任務留在待領取 |
| `model`、`effort` | 模型(opus、sonnet、haiku 或完整 id)、推論強度(low、medium、high、xhigh、max);空白 = CLI 預設 |
| `workdir` | 工作資料夾(絕對路徑、要存在;不能包住、也不能位在 `~/.config/omixor`、`OMIXOR_CONFIG_DIR` 與 runner 資料夾裡,符號連結解開後再比);空白 = 沒有檔案工具,只能用 omixor 的工具 |
| `allowBash` | 有工作資料夾時才生效,多開 Bash |
| `timeoutMinutes` | 逾時,預設 30、最多 480 |

工具白名單:omixor 的 MCP 工具;有工作資料夾時加 Read、Glob、Grep、Edit、Write(`allowBash` 再加 Bash)。檔案工具只放行工作資料夾底下(`Read(./**)`、`Edit(./**)` 加 `--permission-mode dontAsk`),指到外面的符號連結也拒絕;**Bash 不受資料夾限制**。不使用 bypassPermissions。

## 資料放哪

設定在 runner 自己的資料夾(角色設定與執行紀錄的尾段另外回報給 server,見上):`$OMIXOR_RUNNER_DIR`,預設是使用者設定資料夾下的 `omixor-runner`(macOS `~/Library/Application Support/omixor-runner`、Linux `$XDG_CONFIG_HOME` 或 `~/.config`)。

```
settings.json                 server、組織、角色端點
orgs/<組織>/agent-runner.json 各角色的設定(上表)與核可過的定義版本
orgs/<組織>/agent-start-approvals.json omixor-runner start 的一次性同意
orgs/<組織>/agent-run-logs.json 最近 50 筆執行日誌
state.json                    執行中的 runner 的 pid 與目前這筆(給 status、stop 用;不含憑證)
```

資料夾 0700、檔案 0600,寫入是原子的;組織 id 進路徑前會檢查,不能跳出資料夾。

## 它怎麼用 server

用登入的使用者 token(要是該組織成員)呼叫 REST:

| 用途 | 路由 |
|---|---|
| 系統設定的「自動執行」開關(關著不領任務) | `GET /api/orgs/{org}/system` |
| 開始前看的內容與版本(`start`) | `GET …/agent-tasks/{id}/preview` |
| 角色與待領取的任務(附來源) | `GET /api/orgs/{org}/agents`、`GET /api/orgs/{org}/agent-tasks?status=queued&origin=1`、`GET …/agent-tasks/{id}` |
| 回報狀態、角色設定與紀錄,收網頁指令與設定修改 | `POST /api/orgs/{org}/runners/{runnerId}/sync` |
| 領取並取得角色憑證與驗證碼 | `POST /api/orgs/{org}/agent-tasks/claim`(`origin: true`;能碰檔案的角色加 `ownerOnly: true`) |
| 領到後發現不能執行 | `POST …/agent-tasks/{id}/release` |
| 續約(執行中,每 40 分鐘) | `POST …/agent-tasks/{id}/report`(status=inProgress) |
| 代角色回報(Claude 沒自己回報時) | `POST …/agent-tasks/{id}/worker/report`(帶領取驗證碼;被拒時退回 `…/report`) |

Claude 本身以角色憑證連 `{server}/mcp/agent`(角色端點)讀寫 Issue、文件與回報;憑證只寫在權限 0600 的暫存 MCP 設定檔(`--mcp-config`),跑完就刪,不進命令列、log、prompt、日誌、狀態檔與畫面資料。

## 開發

```sh
go build ./... && go vet ./... && go test ./...
```

`internal/runner` 是核心邏輯(領取迴圈、Claude 參數與提示詞、日誌),只依賴 `Host` 介面;`internal/host` 用 core/client 實作 `Host`;`internal/store` 是本機資料夾;`internal/app` 是指令。
測試用假 server(`internal/host/hosttest`)與假 claude(`internal/runner/runnertest`),不會啟動真的 claude。

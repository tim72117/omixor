# omixor-voice-agent

旁白生成代理:在**放著 shuttle 專案的那台電腦**上,向 omixor server 領旁白工作,本機執行 shuttle 的 `npm run voice`(送出批次、收結果),再把「哪些 `.voice.json` 變了、新音檔的網址」上傳給雲端的旁白外掛審閱與發佈。
這是獨立軟體(獨立的 Go module,`replace omixor-core => ../core`,和 `runner/` 同一種做法):omixor server 不會啟動它,它只是 server 的一個 REST 用戶端。

## 和雲端旁白外掛的分工

| | 做什麼 |
|---|---|
| 雲端旁白外掛(`core/modules/voice`) | 建立旁白工作、排隊、讓人審閱代理上傳的結果、人按下後**發佈** |
| 代理(這裡) | 領工作、在本機跑 `npm run voice`、**只上傳結果**,從不發佈 |

為什麼生成要在本機:`npm run voice` 需要 shuttle 專案、Node.js 與 Gemini、GCS 的金鑰,這些都在使用者自己的電腦上,不該放進雲端。

## 安裝、登入、設定、執行

```sh
cd voice-agent && go build -o omixor-voice-agent ./cmd/omixor-voice-agent

omixor-voice-agent login --server https://你的-omixor-server   # 和 omixor CLI 同一套登入資料(已經 omixor login 過就不用再做)
                                                               # 伺服器用目錄帳號:加 --ldap(密碼隱藏輸入);自建 GitLab:加 --gitlab
omixor-voice-agent config org <組織 id>
omixor-voice-agent config shuttle /絕對路徑/shuttle              # 要有 package.json 與 web/src/content/live
omixor-voice-agent config agent-name 我的-Mac                    # 選填,預設 voice-<主機名>
omixor-voice-agent config collect-retry 5m                       # 選填:還沒生成好時多久重收一次
omixor-voice-agent run                                          # 前景執行,Ctrl+C 結束
```

需要:Node.js(`npm` 找得到;找路徑時先向登入 shell 要 PATH,和舊版 omixor 一樣)、shuttle 專案自己設好 Gemini 與 GCS 的金鑰(代理不碰)。

## 指令

| 指令 | 作用 |
|---|---|
| `login [--server URL] [--gitlab\|--ldap]` | 登入(轉給 omixor CLI 的登入,token 存在 `~/.config/omixor/credentials/`) |
| `config` | 看設定 |
| `config org <組織>`、`config server <網址>`、`config agent-name <名稱>` | 照看的組織;連哪台 server(預設用登入的那台);代理名稱(≤60 字) |
| `config shuttle <路徑>` | shuttle 專案的絕對路徑(會檢查,見下方「路徑限制」) |
| `config command <npm>` | npm 指令名稱或完整路徑(預設 `npm`);不接受帶參數的字串 |
| `config bucket <名稱>` | 選填:音檔的 GCS bucket。輸出裡沒有網址的新段落,用它組出 `https://storage.googleapis.com/<bucket>/<file>`;沒設就從輸出裡看到的第一個 GCS 網址推出來 |
| `config batch-timeout <分>`、`config collect-timeout <分>` | 子行程逾時,預設 30 與 10 分鐘(1 到 480) |
| `config collect-retry <時間>` | 收結果時還沒生成好,隔多久重收;預設 5 分鐘,最少 30 秒、最多 24 小時。時間寫 `90s`、`5m`、`1h`,只寫數字是分鐘 |
| `config collect-max-wait <時間>` | 等生成結果的總上限,超過回報 `failed`;預設 12 小時,1 分鐘到 168 小時 |
| `run [--org O] [--server URL] [--interval 10s]` | 前景執行:沒工作每 10 秒問一次,做完一個 1 秒後再問;同一台只能有一個代理 |
| `stop` | 送 SIGTERM 給正在執行的代理(進行中的工作先終止子行程並回報 `failed`「agent stopped」)。Windows 不支援 |
| `status` | 代理是否在跑、目前這筆、旁白專案檢查、server 登入檢查、最近 5 筆 |
| `log [--job ID] [--json]` | 最近 50 筆工作紀錄,或一筆的完整日誌(已遮蔽機密) |

## 資料放哪

全部在代理自己的資料夾,**不存進 server 資料庫**:`$OMIXOR_VOICE_AGENT_DIR`,預設是使用者設定資料夾下的 `omixor-voice-agent`(macOS `~/Library/Application Support/omixor-voice-agent`、Linux `$XDG_CONFIG_HOME` 或 `~/.config`)。

```
settings.json   server、組織、代理名稱、旁白專案路徑、npm 指令、bucket、逾時、重收間隔與總上限
state.json      執行中代理的 pid 與目前這筆(給 status、stop 與「同一台只跑一個」用;不含憑證;每 30 秒更新,3 分鐘沒更新視為沒在跑)
jobs.log        最近 50 筆做完的工作(JSON 陣列)
```

資料夾 0700、檔案 0600,寫入是原子的(暫存檔再改名,`core/fsutil`)。

## 代理協定

所有路由在 `/api/orgs/{org}/integrations/voice/` 底下,用使用者的 `omx_` token(`Authorization: Bearer`),內容是 JSON。回應有沒有包 `{"result":…}` 都接受(`core/client` 會拆)。

| 路由 | 內容 |
|---|---|
| `POST agent/next` | 請求 `{"agent":"名稱","caps":["batch","collect"]}`;回應 `{"job":null}` 或 `{"job":{"id","kind":"batch\|collect","script","options","lease"}}`。領到後有 `lease` 秒的租約 |
| `POST agent/jobs/{id}/report` | 請求 `{"agent":"名稱","state":"running\|done\|failed","message":"≤500 字","result":{"files":[{"path","before","after","sha256"}],"audio":[{"segment","url","seconds"}],"log":"≤64 KiB"}}` |

- 租約:代理先送一次 `running`(確認租約),執行期間每 `lease/3` 秒(至少 1 秒、最多 20 秒,取消才能及時發現;沒給 lease 當 600 秒)送一次 `running`。回 **409** 表示租約丟了或工作被取消:立刻終止子行程、丟掉這個工作、不再回報。
- 每一次回報(心跳、最終回報、重試)都帶 `agent`,名稱和領工作時相同;雲端比對不符回 409(同一使用者的兩個代理靠它區分)。
- `done` 一定帶 `result`(`failed` 可能只帶 `log`)。上限:整份 JSON ≤ 2 MiB、檔案 ≤ 20 個、每個 `after` ≤ 256 KiB、log ≤ 64 KiB(超過保留尾端,前面標「前面省略」)。超過檔案或大小上限時**不上傳被截斷的內容**,改回報 `failed` 並說明原因。
- 最終回報遇到網路或 5xx 錯誤會重試 3 次;409 不重試。本機紀錄寫實際結果:409 記 `lease-lost`、重試後仍送不到記 `unreported`。

### 工作種類與代理的做法

| `kind` | 做法(同舊版 omixor 的 voice pipeline) |
|---|---|
| `batch` | 在 shuttle 的 `web/`(沒有 `web/package.json` 就用專案根目錄)執行 `npm run --silent voice -- <腳本> --batch`。腳本參數是 `script`(`web/src/content/live/<x>.voice.json`)對應的 `<x>.json`(相對 live 資料夾);`options.all=true` 改傳 `--all`(此時 `script` 可以空),`options.limit=N` 加 `--limit N`。輸出有「沒有缺的旁白」時 message 照實寫、不是錯誤(見下) |
| `collect` | 執行 `npm run --silent voice -- --collect`。執行前後各讀一次 `web/src/content/live/**/*.voice.json`,內容有變(或新增)的全部列進 `files`(`path` 相對專案根目錄、`before` 新檔是空字串、`sha256` 是 `after` 的);音檔見下 |

- `collect` 的輸出含「還在處理(…)」時**不回 `done`**(雲端的 done 會轉成待審核,空結果沒有意義):工作維持 `running`,心跳的 message 是「still processing, will retry(…)」,代理在本機等 `collect-retry` 後重收,直到有結果(`done`)。
  - 超過 `collect-max-wait`(剩下不足一個間隔時,等到上限再收最後一次)→ `failed`「timed out waiting for generation」。
  - 等待中收到 409 → 停止並丟掉工作;代理結束 → 回報 `failed`「agent stopped」。
  - `files` 的 `before` 是第一次收之前讀的內容。
- `batch` 的輸出是「沒有缺的旁白」時回 `done`、`files` 空,`log` 有原始輸出;雲端轉成待審核,讓人看到沒有變更。
- 子行程結束碼不是 0 → `failed`,message 取 stderr(沒有就取 stdout)的結尾,`log` 帶完整輸出尾端。
- 逾時 → 終止整個行程群組(npm 與它啟動的 node),回報 `failed`「逾時」。

### 音檔網址

`audio` 來自兩處,合併去重:(1) 子行程輸出裡出現的網址;(2) 這次新增的段落(清單裡新出現的 `file`),用 bucket 組出網址。`segment` 是 bucket 之後的物件路徑(例如 `launch/ab12.mp3`),`seconds` 取清單裡該段的 `ms`/1000。
**只收 `https://storage.googleapis.com/<bucket>/<物件>`**:必須 https、主機完全相等(`storage.googleapis.com.evil.com` 不算)、不能有帳密與 port、路徑不能有 `..` 或空段;其他網址丟掉,並在 `log` 記一行(只記主機名)。

## 安全設計

- **token**:就是使用者自己的 `omx_` token,由 omixor CLI 的登入資料提供(`core/cli.Authed`);代理不另存、不寫進狀態檔、日誌或畫面。
- **金鑰留在 shuttle**:Gemini、GCS 的金鑰是 shuttle 專案自己的環境(shell 設定或它的 `.env`),代理不讀、不上傳。子行程**不繼承整個環境**,只傳白名單:`HOME`、`USER`、`SHELL`、`LANG`、`TMPDIR`、proxy 與憑證檔位置,以及 `NODE_`、`NPM_`、`GEMINI_`、`GOOGLE_`、`GCLOUD_`、`GCS_`、`VOICE_`、`SHUTTLE_` 等前綴的變數,加上 `PATH`、`NO_COLOR=1`、`FORCE_COLOR=0`。**任何 `OMIXOR_*` 都不傳**(登入資料不進 shuttle 的程序)。
- **輸出遮蔽**:log 與 message 在送出與存檔前,先把「名稱像金鑰(KEY、TOKEN、SECRET、PASSWORD、CREDENTIAL)的環境變數值」、`omx_` token、`AIza…` 金鑰、`Bearer …` 與私鑰區塊換成 `***`。
- **不發佈**:代理沒有任何發佈的路由或呼叫,只上傳結果;發佈要人在雲端按。
- **路徑限制**:
  - `config shuttle`(執行時再檢查一次)要求絕對路徑、是資料夾、有 `package.json` 與 `web/src/content/live`;解開符號連結後,不能包住或位在 omixor 的設定與憑證資料夾(`~/.config/omixor`、`OMIXOR_CONFIG_DIR`)和代理自己的資料夾裡,不能是家目錄本身、根目錄,也不能放在家目錄的隱藏資料夾(`~/.ssh` 之類)。
  - 工作的 `script` 必須符合 `^[A-Za-z0-9_./-]+\.voice\.json$`,以 `web/src/content/live/` 開頭,不能有 `..`、`.`、空段或絕對路徑;檔案存取一律用 `os.Root`,符號連結跳出專案就拒絕(腳本本身必須存在;`.voice.json` 可以還沒生成)。不合格的工作**不執行任何指令**,直接回報 `failed`。
  - `config command` 只收名稱或存在的絕對路徑,不收參數,指令永遠不經過 shell。
- **子行程限制**:有硬性逾時;輸出最多保留 4 MiB;租約丟失、逾時或代理結束時終止整個行程群組。
- **同一台只跑一個代理**(狀態檔的 pid),也只同時做一個工作。

## 限制

- 不支援在 Windows 上執行(`stop` 與行程群組終止在 Windows 沒有完整支援;能編譯,但沒測過)。
- 等生成結果時代理仍占著這個工作(一次只做一個),排在後面的工作要等它結束。等待只存在記憶體裡:代理結束就回報失敗,要在雲端重排一次 collect。
- 沒有 `dry-run`、取消排隊等舊版功能;排隊與取消由雲端外掛負責。
- 一次回報最多 20 份 `.voice.json`、每份 256 KiB;更大的要先在 shuttle 專案裡拆開。
- 租約丟失時只能終止子行程;已經送到 Gemini 的批次不會被取消(舊版也一樣,批次會留在 `web/recordings/voice-batch.json`,下一次 collect 接手)。
- 真正的 `npm run voice`、Gemini 與 GCS 沒有在自動測試裡跑(測試用假 server 與假 npm)。

## 開發

```sh
go build ./... && go vet ./... && go test -race -count=1 ./...
```

- `internal/pipeline`:核心邏輯。`Executor` 做一個工作(驗證、前後比對、組回報),`Agent` 是領工作與心跳的迴圈,只依賴 `Host`(server 的兩條路由)與 `Cmd`(外部程式)介面。
- `internal/host`:用 `core/client` 實作 `Host`;`internal/store`:本機資料夾;`internal/app`:指令列。
- 測試:`host/hosttest` 是假的 omixor server(含租約與 409);`pipeline/pipetest` 是假 shuttle 專案與假 npm(一支 shell 腳本,改 `.voice.json`、印網址,不呼叫 Gemini 或 GCS)。測試需要 `/bin/sh`,Windows 略過。

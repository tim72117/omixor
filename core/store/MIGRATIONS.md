# 資料庫結構異動

## 核心步驟

核心表的結構異動走 `schema_steps.go` 的 `schemaSteps`(新增程序與規則寫在該檔檔頭):版本連續遞增、SQL 冪等、只能向後相容、
一個步驟一個交易、多實例靠 advisory lock 排隊。全新資料庫直接建最終結構並蓋上所有版本。
改了結構要重產 `schema_manifest.json`:`cd core && OMIXOR_UPDATE_SQL=1 go test -run TestSchemaManifestInSync ./store -count=1`。

目前步驟:2 commits、3 Issue 表改名、4 保留既有組織功能開關、5 組織憑證表、
6 `org_secrets_open_kinds`(憑證 kind 從固定三種放寬成格式檢查 `^[a-z][a-z0-9_]{1,31}$`,Go 端用 `store.ValidSecretKind`)、
7 `module_migrations_ledger`(模組遷移記錄表 `omixor_module_migrations`)、8 `activity_indexes`(只加索引)、
9 `runner_reports`(`omixor_runners`、`omixor_runner_runs`:omixor-runner 回報的狀態與執行紀錄)、
10 `server_ldap`(`omixor_server_ldap`:網頁設定的 LDAP 登入設定,服務帳號密碼只存密文)、
11 `runner_settings`(`omixor_runners` 加角色設定與網頁修改)、12 `runner_logs_off`(`omixor_runners.logs_off`:那台電腦關閉了日誌上傳)、
13 `web_session_flag`(`omixor_tokens.web`:瀏覽器 session 的標記;同時撤銷升級前裝置名稱以 `web:` 開頭的 token,網頁使用者要重新登入)、
14 `content_origins`(`omixor_content_origins`:任務與 Issue 是誰寫的;升級前的資料不回填)、
15 `runner_held`(`omixor_runners.held`:runner 回報的等擁有者開始清單)。

## 模組的遷移

模組(`core/module`)有自己的資料表時,在模組宣告裡提供遷移,啟動時由宿主呼叫
`store.(*PG).RunModuleMigrations(ctx, []ModuleMigrationSet)`(`core/module` 的 `Migrations()` 轉成 store 的型別;store 不 import `core/module`)。

```go
store.ModuleMigrationSet{Module: "jira", Migrations: []store.ModuleMigration{
    {Version: 1, Name: "issues", SQL: `create table if not exists omixor_jira_issues (
        org text not null references omixor_orgs (id) on delete cascade,
        id text not null, primary key (org, id));`},
}}
```

規則(`RunModuleMigrations` 在執行前整批驗證,有任何問題一個遷移都不做):

- 模組代號:小寫字母開頭,英數與 `_ . -`,最多 32 字。**表名前綴 `omixor_<代號>_`**:代號的非英數字元換成底線(`my-mod` → `omixor_my_mod_`)。
  兩個模組的前綴不可相同;一個模組不可建立另一個模組(前綴更長者)的表,也不可建立與核心表同名的表。
- 版本從 1 開始、嚴格遞增;已套用的版本(記錄在 `omixor_module_migrations`)略過,所以冪等。SQL 要寫成 `create table if not exists` 等。
- 只允許 `create table`、`create [unique] index`(不可 concurrently)、`alter table`(只動自己的表)、`comment on`;
  禁止 drop(只有 `drop constraint if exists` 例外)、rename、truncate、delete from、改欄位型別、`create table ... as select`、
  insert、暫存表,以及跳脫字元、雙引號識別字、dollar quoting。索引名稱也要有前綴。
- 外鍵只能指向 `omixor_orgs(id)` 且必須 `on delete cascade`(刪組織時模組資料一併清掉),或同一個模組自己的表。
- `Tables` 可省略(由 SQL 的 `create table` 推出);有填就必須和 SQL 建立的表完全一致。記錄表的 `tables` 欄位記錄每個遷移建立的表。
- 執行方式和核心步驟相同:同一把 advisory lock、一個遷移一個交易(DDL 與記錄表寫入同一交易)、`lock_timeout`、鎖逾時與死鎖退避重試。
- 失敗就讓啟動失敗,錯誤訊息是「模組 X 的資料庫遷移 N(名稱)失敗」。已成功的遷移保留,之後的不執行。不採「跳過壞模組繼續啟動」,
  因為模組預期自己的表存在。要暫時停用模組,從編譯進去的模組清單拿掉即可。
- 模組的表自動不算「遺留表」:`CheckSchema` 讀記錄表,把登記過的表排除在 golden 比對之外。

## 脫離(detached)與清除(purge)

- 記錄表裡有、但這版程式沒有編譯進去的模組叫「脫離」。`DetachedModules(ctx, active)` 列出它們;
  `CheckSchema` 在登記過啟用清單(`RunModuleMigrations` 或 `SetActiveModules`)後,把脫離的模組寫進報告的 `Warnings`(只是警告,不影響 `ok`)。
  脫離的模組資料表與記錄原封不動,模組回來時繼續使用。
- `PurgeModule(ctx, module, confirm)` 是唯一會刪資料的路徑:要 `confirm == true`、模組不在啟用清單內(且啟用清單已登記)、
  記錄裡的表名都屬於該模組前綴且不是核心表,才會 `drop table ... cascade` 並刪除它的記錄,整個在一個交易裡。不可復原。

## Lease

`(*PG).Lease(ctx, name)` 跨實例互斥(session 層級 `pg_try_advisory_lock`),佔用連線池的一條連線;`ok=false` 表示別人持有。
`release` 解鎖並還連線;連線斷掉時鎖由 PostgreSQL 自動釋放。

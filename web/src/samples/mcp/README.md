# 舊的範例 MCP 工具(只留參考)

下列工具只操作舊 console 記憶體裡的模擬資料,omixor server **沒有**實作,也不打算照原樣重做。`activity_post` 不在此列(之後會完成)。

舊定義在合併前的 commit `232a68d`:

| 工具 | 用途 | 舊的功能開關 |
|---|---|---|
| `list` | 列出一種資料集(where、search、分頁) | — |
| `get` | 取一筆完整紀錄 | — |
| `navigate` | 切換畫面、環境、時間範圍 | — |
| `alert_update` | 告警確認、解除、靜音 | `monitoring.alerts` |
| `alert_create` | 推送告警 | `monitoring.alerts` |
| `log_append` | 寫一筆日誌 | `monitoring.logs` |
| `work_item_create` | 建立工作項目(可掛事件) | `development.overview` |
| `work_item_move` | 工作項目換欄 | `development.overview` |
| `pipeline_update` | 重試、取消執行,寫失敗診斷 | `pipelines.runs` |
| `request_approval` | 建立待人核准的 AI 請求 | `automation.inbox` |

| 要看什麼 | 指令 |
|---|---|
| 名稱、說明、參數(JSON Schema) | `git show 232a68d:console/spec/tools.json` |
| 實作 | `git show 232a68d:console/internal/mcp/tools_mock.go` |
| 功能開關對應 | `git show 232a68d:console/internal/mcp/feature_gate.go` |
| 權限規則 | `git show 232a68d:console/internal/mcp/oauth_tools.go` |
| 模擬資料與畫面動作 | `git show 232a68d:console/internal/core/mock_actions.go`(同目錄的 `mock_ui*.go`、`assistant*.go`) |
| 跨語言行為情境 | `git show 232a68d:console/conformance/scenarios/mock.json` |

# samples:只有範例資料的畫面(不在產品裡)

這裡放的是沒有真正後端、只靠種子 / 模擬資料的畫面。它們原本由舊 console(Go,已移除)提供資料;omixor server 的能力清單(`server/webroutes.go`)從來沒有開放它們。決定是**不實作,但保留**。

規則:

- 正式程式**不能 import 這裡**(`contract/samplesIsolation.test.ts` 會擋),所以不會被打包。
- 這裡可以 import 正式程式。`tsconfig.json` 的 `include` 是整個 `src/`,`npm run typecheck` 照樣檢查這些檔案:正式程式的介面改了,這裡也要跟著改到編得過(或決定刪掉)。
- 沒有任何測試執行這些畫面,只有型別檢查。
- `sampleStubs.ts`:正式程式已經沒有、範例還在用的東西(`useView`、`useList`、`action`、`tool`,以及帶服務 / 倉庫 / 自動化的 `useOmixor`)。沒有後端,只為了型別檢查。

## 內容

| 目錄 | 內容 | 原本的位置 | 需要的後端(原本的名稱) |
|---|---|---|---|
| `overview/` | 總覽頁 | 側邊欄「總覽」(頁面 id `overview`) | sprint、services、alerts、approvals、deployments、pipeline_runs…;approval_decide、deployment_approve、deployment_rollback、alert_update、pipeline_update |
| `development/` | 概覽、Pull Requests 分頁 | `sections/development/` | pull_requests、work_items、repos、sprint;pull_request_set、pull_request_join_review |
| `pipelines/` | 執行紀錄、部署、環境分頁與頁首數字 | `sections/pipelines/` | pipeline_runs、deployments;pipeline_update、pipeline_ai_fix、pipeline_approve_gate、deployment_promote |
| `monitoring/` | 告警、儀表板、日誌、規則分頁 | `sections/monitoring/` | alerts、alert_rules、dashboards、logs;alert_update、alert_rule_toggle |
| `infrastructure/` | 服務、伺服器、服務地圖分頁 | `sections/infrastructure/` | services、servers;server_reboot |
| `incidents/` | 值班分頁、值班預設指揮官、相關告警、後續工作、檢討報告的「建立工作項目」 | `sections/incidents/` | on_call、alerts、work_items;work_item_create |
| `automation/` | 待核准、自動化流程、執行紀錄、成效分頁 | `sections/automation/` | automations、automation_runs、approvals;approval_decide、automation_toggle、automation_autonomy |
| `assistant/` | 右側 AI 助理面板(規則式回答,沒有接模型)、⌘K 指令面板(頁面、事件,加上服務 / 伺服器 / 流程項目) | `assistant/`、`App.tsx` | assistant_briefing、assistant_ask |
| `settings/` | 外部整合清單、團隊(值班表)、AI 治理(稽核紀錄 `AiAudit`、核准區塊 `AiApprovals`)、連線(`Connections`)、只存在瀏覽器的一般選項 | `sections/settings/` | integrations、on_call、approvals、connections、activity;integration_set、connection_* |
| `shell/` | 工具列的環境與時間範圍選擇 | `App.tsx` | nav 的 env、timeRange;navigate |
| `mcp/` | 舊的範例 MCP 工具(只有參考,沒有程式) | 舊 console | — |
| `seed/` | 示範資料(原 `templates/seed/`),一個資料集一個 JSON,`_meta.json` 記匯出時間。目前沒有程式讀它 | `templates/seed/` | — |

不在這裡、仍在原處的:`automation` 的「執行日誌」分頁(真功能)、設定的 MCP 位址區塊與稽核紀錄(真功能)、各 plugin(visitors、voice、gcp、facebook、jira)。

## 復原一個畫面

1. **先有後端**:核心 / server 的路由、`server/webauth.go` 的白名單、`server/webroutes.go` 的能力清單,以及 `web/src/server/<領域>.ts` 的函式與查詢(寫法見 `web/src/components/README.md` 的「資料層」),把畫面裡 `sampleStubs.ts` 的呼叫換掉。
2. 用 `mv` 把檔案搬回上表「原本的位置」,修相對路徑(樣式多半還在原處的 `*.module.css`,這裡直接引用;`pipelines/`、`monitoring/`、`overview/` 的樣式在自己的目錄)。
3. 掛回畫面:
   - 分頁清單:各 `sections/<頁面>/tabs.ts`(清單在各目錄 `index.tsx` 的 `SAMPLE_*_TABS`;伺服器與服務的分頁清單在 `InfrastructureView.tsx`)。
   - 分頁內容與跨頁跳轉(focusId):各目錄 `index.tsx` 的 `Sample*Tab`;頁首數字是 `Sample*Pills` / `SampleInfraSummary` / `useSampleMonitoringSubtitle`。
   - 開發進度另外要 `SampleDevProvider`;總覽要加回 `types.ts` 的 `SectionId`、`SECTIONS` 和 `sections/index.tsx`,需要的話再改預設落點 `HOME_SECTION`。
   - 事件:`IncData` 不再帶 alerts、workItems、onCall,元件自己讀(`useWorkItems`、`useOnCall`);`postmortem()` 的最後一個參數傳 workItems。服務標籤原本可點(跳到 `infrastructure`)。
   - 事件:服務清單沒有後端時,宣告事件的「受影響的服務」選單已拿掉,`ServiceChip`、`aiSummary`、`postmortem` 只用服務 id;服務清單做回來時一起加回。
- 設定的分頁:`SettingsView.tsx` 的 `Pane` / `PANES` 要加回,伺服器的能力清單也要宣告。
- ⌘K:`CommandPalette.tsx` 搬回 `assistant/`,`App.tsx` 放它、右上角的搜尋按鈕與 ⌘K。
   - AI 助理:`App.tsx` 放 `AssistantPanel`、右上角按鈕與 ⌘J(原本只在功能 `assistant` 開著、而且是系統工作組織時顯示)。
4. 功能開關的 key 還在 `core/model/features.go`(沒有拿掉,存著的設定不變);web 的功能清單用 `web/src/featureFlags.ts` 的 `NO_WEB_SCREEN` 隱藏它們,畫面做回來時要拿掉;拿掉「實驗」標記時也要改 `web/src/featureFlags.ts` 的 `EXPERIMENTAL_FALLBACK`。
5. 更新 `contract/` 的分頁清單斷言。

原本的接線可以參考合併前的舊畫面:`git show 232a68d:console/ui/src/<路徑>`(例如 `sections/pipelines/PipelinesView.tsx`、`App.tsx`)。

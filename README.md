# omixor

維運線上服務的工具:Issue、文件櫃、虛擬角色(AI agents)與任務、訊息頻道、事件,以及 GitHub、GitLab、GCP 的唯讀整合。

## 模組

| 目錄 | 內容 | 說明 |
|---|---|---|
| `core/` | 核心後端(Go):授權、組織、Issue、角色與任務、文件櫃、MCP、OAuth、設定(`core/config`) | [core/README.md](core/README.md) |
| `server/` | 線上服務 omixor-server(Cloud Run):掛核心 REST、MCP、OAuth;選配 `/console/` 操作畫面 | [server/README.md](server/README.md) |
| ~~`console/`~~ | 已移除(自建的本機服務 omixor-web 併進 server;舊功能已改寫成 `core/modules/` 的外掛;舊原始碼只存在 git 歷史,用 `git show <提交>:console/internal/core/…` 讀取) | |
| `runner/` | 角色自動執行 omixor-runner:獨立軟體,在使用者自己的電腦上以 server 的 REST 用戶端運作 | [runner/README.md](runner/README.md) |
| `voice-agent/` | 旁白生成代理 omixor-voice-agent:獨立軟體,在放著 shuttle 專案的電腦上領旁白工作、本機跑 `npm run voice`、上傳結果給雲端旁白外掛審閱發佈 | [voice-agent/README.md](voice-agent/README.md) |
| `web/` | 操作畫面(React + Vite),只有這一份原始碼,server 的 `/console/` 使用 | [web/README.md](web/README.md) |
| `mac/` | macOS App(Swift) | [mac/README.md](mac/README.md) |
| `ios/` | iOS App | [ios/README.md](ios/README.md) |
| `site/` | omixor.io 形象網站(靜態頁,由 server 提供) | [site/README.md](site/README.md) |
| `templates/` | 預設範本與示範資料(文件、文件櫃) | [templates/README.md](templates/README.md) |
| `office3d/` | 虛擬辦公室 3D 場景(由 office 外掛提供給 omixor-local) | [office3d/README.md](office3d/README.md) |

環境變數集中在 `core/config/vars.go`,完整列表見 [docs/configuration.md](docs/configuration.md)(由程式產生,不要手改)。

## 資料流

```
瀏覽器  ──cookie(omx_session)──▶  server /console/ 與 /api/…  ──▶  core(service、store → PostgreSQL)
Claude  ──OAuth 或 omx_ token──▶  server /mcp、/mcp/org/{org}  ──▶  core
runner  ──omx_ token(REST)────▶  server /api/…(領任務、回報)  ──▶  core
voice-agent ─omx_ token(REST)─▶  server /api/orgs/{org}/integrations/voice/agent/…(領旁白工作、回報)
CLI ──omx_ token───────────▶  server /api/…
```

- 瀏覽器只能走白名單路由、伺服器管理員降級為一般成員,見 [server 操作畫面](server/README.md#server-操作畫面console)。
- MCP 工具以 OAuth 連線時預設唯讀;角色端點 `/mcp/agent` 用領任務時發的角色憑證。
- GitHub、GitLab、GCP 的憑證由組織管理員設定,write-only、加密存放,見 [組織整合憑證](server/README.md#組織整合憑證githubgitlabgcp)。

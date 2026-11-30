# web:操作畫面(React + Vite)

omixor 的操作畫面前端,**只有這一份原始碼**。由 omixor server 提供:

- `server/Dockerfile` 在 node 階段建好(`OMIXOR_UI_BASE=/console/`),複製到映像的 `/ui`;部署端設 `OMIXOR_UI_DIR=/ui` 才提供(見 `server/webui.go`),網址 `/console/`。
- 有範本的文件櫃文件用 sandbox 的 iframe 顯示(`src/lib/docPage.ts`),轉換器直接引用 repo 的 `../templates/doc/docrender.js`(只有這一份,和 mac 共用);建置另輸出 `docframe-script.js` 給 server 設 CSP 雜湊。
- 只有範例資料、沒有後端的畫面不在產品裡,保留在 [`src/samples/`](src/samples/README.md)(正式程式不能 import)。側邊欄目前沒有總覽頁,預設落點是開發進度。
- 舊的 console(`omixor-web`,把 `web/dist` 用 `go:embed` 包進執行檔)已移除,`web/` 不再有 Go 程式(沒有 `embed.go`、`go.mod`)。

## 建置

```sh
make -C web build            # = npm ci(沒有 node_modules 時)+ npm run build,輸出 web/dist
```

- `web/dist` 不進版控。
- 開發:`cd web && npm run dev`(http://127.0.0.1:5173),`/api` 轉給本機開著的 server(`vite.config.ts` 的 proxy 預設 127.0.0.1:8080,即 omixor-server 的預設連接埠;server 在別的位址時用 `OMIXOR_DEV_API_URL` 指定,例如 `http://127.0.0.1:9000`)。
- 檢查:`npm run typecheck`、`npm test`(`contract/` 是跨語言契約測試,讀 `../core/model/testdata/contract`)。

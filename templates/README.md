# templates

> 注意:載入 `cabinet/`、`org.json` 的程式是舊 console(已移除),目前沒有程式讀它們;只有 `doc/` 仍被 mac 與 core 的文件轉換器使用。
> 示範畫面資料 `seed/` 也沒有程式讀,已和範例畫面一起搬到 [`web/src/samples/seed/`](../web/src/samples/README.md)。

預設的範本資料(示範用的假資料)。原本由舊 console 在啟動時載入(`OMIXOR_TEMPLATES`,已移除),現在沒有程式在執行時讀它。

## 內容

| 位置 | 內容 |
|---|---|
| `org.json` | 建立第一個組織時預填的名稱、圖示、顏色 |
| `cabinet/` | 預設組織的文件櫃結構,一個區塊一個檔 |
| `doc/` | 文件櫃的文件轉換器 `docrender.js` 與範例網頁 `docpage.html`(Swift 版有同內容的副本;操作畫面 `web/` 直接引用 `docrender.js`,server 映像建置時複製這個檔) |
| `tools/split-seed/` | 把 Swift 版匯出的單一 seed.json 拆進 `web/src/samples/seed/` 的小工具 |

虛擬角色不屬於範本:新組織沒有任何預設角色,角色只能在畫面或 MCP 新增(資料在核心的資料庫)。

## 更新示範資料

`web/src/samples/seed/` 是 Swift 版匯出的,不要手改:

```bash
cd mac && OMIXOR_EXPORT_SEED=/tmp/seed.json swift test --filter SpecExportTests
cd .. && go run templates/tools/split-seed/main.go /tmp/seed.json web/src/samples/seed
```

## 不在這裡的東西

- 沒有預設連線,新安裝的連線清單是空的;遠端登入要用的 evoleap 網址取 `EVOLEAP_URL` 的預設值。
- MCP 規格不是範本。

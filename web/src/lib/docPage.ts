// 有範本的文件的整頁 HTML(放進 sandbox 的 iframe;格式同 mac 的 DocTemplates.page,轉換器是 repo 的 templates/doc/docrender.js)。
// 不依賴瀏覽器與 vite(vite.config.ts 與測試也用)。
//
// iframe 的 srcdoc 會繼承外層的 CSP,omixor server 的畫面是 script-src 'self',所以:
//   - 可執行的 <script> 內容固定(docScript),建置時另存成 DOC_SCRIPT_FILE,server 依它在 CSP 加上雜湊(server/webui.go);
//   - 每份文件不同的內容放在不執行的 <script type="application/json">。

/** 建置輸出裡的檔名(server/webui.go 的 docScriptFile 要一致) */
export const DOC_SCRIPT_FILE = "docframe-script.js";

const DATA_ID = "omixor-doc";

/** iframe 的 CSP:不能連外,圖片只收 data: */
export const DOC_CSP = "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data:";

export type DocPageTemplate = { html: string; css: string };

/** 唯一會執行的 script:轉換器加掛載(換行統一成 LF,雜湊才和瀏覽器算的一樣) */
export function docScript(renderer: string): string {
  return renderer.replace(/\r\n?/g, "\n").trimEnd() + `\nMdRender.mount(JSON.parse(document.getElementById("${DATA_ID}").textContent))`;
}

/** JSON 放進 <script>:< > & 寫成 \u00XX,內容裡的 </script>、<!-- 跳不出去 */
const scriptJSON = (v: unknown) => JSON.stringify(v).replace(/[<>&]/g, (c) => "\\u" + c.charCodeAt(0).toString(16).padStart(4, "0"));

export function buildDocPage(md: string, template: DocPageTemplate, renderer: string): string {
  const css = template.css.replaceAll("</", "<\\/");
  return `<!doctype html><html lang="zh-Hant"><head><meta charset="utf-8">`
    + `<meta http-equiv="Content-Security-Policy" content="${DOC_CSP}">`
    + `<meta name="viewport" content="width=device-width, initial-scale=1"><style>${css}</style></head>`
    + `<body class="studio"><main id="root"></main>`
    + `<script type="application/json" id="${DATA_ID}">${scriptJSON({ md, template: template.html })}</script>`
    + `<script>${docScript(renderer)}</script></body></html>`;
}

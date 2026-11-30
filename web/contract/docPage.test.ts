// 文件範本的整頁 HTML(lib/docPage.ts):內容跳不出 <script>/<style>、CSP、固定的可執行 script
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { buildDocPage, DOC_CSP, docScript } from "../src/lib/docPage.ts";

const renderer = readFileSync(new URL("../../templates/doc/docrender.js", import.meta.url), "utf8");

test("內文、版面、樣式裡的 </script>、</style> 跳不出去;可執行的 script 每份文件都一樣", () => {
  const md = "---\nkind: x\n---\n# </script><script>alert(1)</script><!--";
  const template = { html: "<h1>{{title}}</h1></script><img src=x onerror=alert(2)>", css: "a{}</style><script>alert(3)</script>" };
  const page = buildDocPage(md, template, renderer);
  assert.ok(page.includes(`<meta http-equiv="Content-Security-Policy" content="${DOC_CSP}">`));
  assert.ok(DOC_CSP.startsWith("default-src 'none'"));
  assert.ok(page.includes("<style>a{}<\\/style><script>alert(3)<\\/script></style>"));
  const data = page.split('<script type="application/json" id="omixor-doc">')[1].split("</script>")[0];
  assert.ok(!data.includes("<") && !data.includes(">"));
  assert.deepEqual(JSON.parse(data), { md, template: template.html });
  assert.ok(page.endsWith(`<script>${docScript(renderer)}</script></body></html>`));
  assert.ok(!docScript(renderer).includes("</script>") && !docScript(renderer).includes("<!--"));
});

test("docScript 的換行統一成 LF", () => {
  assert.equal(docScript("a\r\nb\r\n"), docScript("a\nb\n"));
});

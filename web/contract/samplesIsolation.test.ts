// 範例畫面(src/samples/,只有範例資料、沒有後端)只當參考保留:正式程式不能 import 它,不然會被打包進產品。
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";

const src = new URL("../src/", import.meta.url);
const IMPORT = /(?:\bfrom\s+|\bimport\s*\(\s*|\bimport\s+)["']([^"']+)["']/g;

test("正式程式不 import src/samples/", () => {
  const files = readdirSync(src, { recursive: true }).filter((f) => /\.(ts|tsx|css)$/.test(f) && !f.startsWith("samples/"));
  assert.ok(files.length > 50, "沒掃到原始碼");
  const bad: string[] = [];
  for (const f of files) {
    const text = readFileSync(new URL(f, src), "utf8");
    for (const m of text.matchAll(IMPORT)) if (/(^|\/)samples(\/|$)/.test(m[1])) bad.push(`${f} → ${m[1]}`);
    if (/composes:[^;]*samples\//.test(text)) bad.push(`${f} → composes samples`);
  }
  assert.deepEqual(bad, []);
});

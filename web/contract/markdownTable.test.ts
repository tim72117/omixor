// Markdown 表格解析(GFM):分欄、對齊、跳脫、缺格,以及不是表格的情況
import { test } from "node:test";
import assert from "node:assert/strict";
import { parseTable, splitRow } from "../src/components/Markdown/markdownTableParse.ts";

test("標題列加分隔列是表格,對齊冒號與缺格補空", () => {
  const r = parseTable(["| 項目 | 說明 | 數量 |", "| :--- | :---: | ---: |", "| a | b | 1 |", "| 少一格 |", "", "後面"], 0)!;
  assert.deepEqual(r.table.head, ["項目", "說明", "數量"]);
  assert.deepEqual(r.table.align, ["left", "center", "right"]);
  assert.deepEqual(r.table.rows, [["a", "b", "1"], ["少一格", "", ""]]);
  assert.equal(r.next, 4);
});

test("沒有頭尾直線也可以", () => {
  const r = parseTable(["a | b", "--- | ---", "1 | 2"], 0)!;
  assert.deepEqual(r.table.rows, [["1", "2"]]);
});

test("\\| 是字面直線;反引號裡的 | 和 GitHub 一樣會分欄", () => {
  assert.deepEqual(splitRow("| 含 \\| 跳脫 | x |"), ["含 | 跳脫", "x"]);
  assert.deepEqual(splitRow("| `a|b` | c |"), ["`a", "b`", "c"]);
});

test("不是表格:沒有分隔列、欄數對不上、分隔列內容不對", () => {
  assert.equal(parseTable(["| 只有表頭 |", "| x |"], 0), null);
  assert.equal(parseTable(["| a | b |", "| --- |"], 0), null);
  assert.equal(parseTable(["| a | b |", "| 1 | 2 |"], 0), null);
  assert.equal(parseTable(["普通文字", "---"], 0), null);
});

test("表格到空行或沒有直線的行為止,程式碼圍欄也結束", () => {
  const r = parseTable(["| a |", "| - |", "| 1 |", "```", "| 2 |"], 0)!;
  assert.deepEqual(r.table.rows, [["1"]]);
  assert.equal(r.next, 3);
});

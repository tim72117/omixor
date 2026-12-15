// 文件櫃選中文件 ⇄ 網址(src/sections/cabinet/docRoute.ts)。
import { test } from "node:test";
import assert from "node:assert/strict";
import { docIdOf, docParams, docRouteStep, readDocRoute } from "../src/sections/cabinet/docRoute.ts";
import { encodeRoute, makeRoute, parseRoute, withParams } from "../src/lib/navRoute.ts";

test("文件 id:只認 DOC-<n>,回大寫", () => {
  assert.equal(docIdOf("doc-17"), "DOC-17");
  for (const bad of [undefined, "", "DOC-", "DOC-1/delete", "../x", "ISS-1", "DOC-1 "]) assert.equal(docIdOf(bad), undefined);
});

test("網址指的文件:別的組織不選;還不知道目前組織先不選;沒帶組織當作目前組織", () => {
  assert.deepEqual(readDocRoute("DOC-1", "a", "a"), { id: "DOC-1" });
  assert.deepEqual(readDocRoute("DOC-1", undefined, "a"), { id: "DOC-1" });
  assert.deepEqual(readDocRoute("DOC-1", "b", "a"), { otherOrg: "b" });
  assert.deepEqual(readDocRoute("DOC-1", "b", undefined), {});
  assert.deepEqual(readDocRoute("junk", "b", "a"), { id: undefined });
});

test("寫進網址:重新整理解析得回來;取消選取兩個都拿掉;舊連結的 focusId 換掉", () => {
  const isSection = (s: string) => s === "cabinet";
  const chosen = withParams(makeRoute("cabinet", "DOC-17"), docParams("DOC-17", "acme"));
  assert.equal(encodeRoute(chosen), "#/cabinet?doc=DOC-17&org=acme");
  assert.deepEqual(parseRoute(encodeRoute(chosen), isSection), chosen);
  assert.equal(encodeRoute(withParams(chosen, docParams(undefined, "acme"))), "#/cabinet");
});

test("網址變了:切過去一次;同一份不重做(找不到的也不會一直重問);視窗開著先不動", () => {
  const at = (s: Partial<Parameters<typeof docRouteStep>[0]>) => docRouteStep({ busy: false, ...s });
  assert.equal(at({ id: "DOC-1" }), "reveal");
  assert.equal(at({ id: "DOC-1", revealed: "DOC-1" }), "none");
  assert.equal(at({ revealed: "DOC-1" }), "reset");
  assert.equal(at({ id: "DOC-1", revealed: undefined }), "reveal"); // 讀取失敗後 CabinetView 放掉 revealed:下次再走到就重試
  assert.equal(at({ id: "DOC-2", revealed: "DOC-1", busy: true }), "none");
});

test("編輯中網址跑掉(上一頁、貼網址):改回編輯中的那份", () => {
  const at = (id?: string) => docRouteStep({ id, revealed: "DOC-1", editing: "DOC-1", busy: false });
  assert.equal(at("DOC-2"), "restore");
  assert.equal(at(undefined), "restore");
  assert.equal(at("DOC-1"), "none");
});

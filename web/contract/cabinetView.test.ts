// view「cabinet」(組織設定的結構編輯、角色的文件存取範圍)與「沒讀到結構就不能編輯」。
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf } from "./serverHarness.ts";
import { loadedCabinet } from "../src/sections/cabinet/layoutSource.ts";

const URL_ = "/api/orgs/b/cabinet";
const layout = [{ id: "docs", label: "文件", path: "", tabs: [] }];

test("view cabinet:未分專案的結構、文件、版本號", async () => {
  const a = make("b", { [URL_]: { layout, docs: [{ id: "DOC-1", section: "docs" }], layoutVersion: 3 } });
  const v: any = await a.adapter.get("/api/view/cabinet");
  assert.deepEqual([v.layout, v.layoutVersion, v.docs.map((d: any) => d.tags)], [layout, 3, [[]]]);
  assert.ok(a.calls.includes("GET " + URL_));
  assert.deepEqual(loadedCabinet(v, "")?.layout, layout);
});

test("讀不到或回應沒有結構:丟錯,不當成空結構", async () => {
  assert.equal(await statusOf(make("b", { [URL_]: Object.assign(new Error("x"), { status: 500 }) }).adapter.get("/api/view/cabinet")), 500);
  assert.equal(await statusOf(make("b", { [URL_]: {} }).adapter.get("/api/view/cabinet")), 502);
});

test("編輯器:沒讀到、缺版本號、別的專案的結果,都不能編輯", () => {
  assert.equal(loadedCabinet(undefined, ""), undefined);
  assert.equal(loadedCabinet({ docs: [] }, ""), undefined);
  assert.equal(loadedCabinet({ layout }, ""), undefined);
  assert.equal(loadedCabinet({ layout, layoutVersion: 1, project: "PRJ-1" }, ""), undefined);
  assert.equal(loadedCabinet({ layout, layoutVersion: 0 }, "")?.layoutVersion, 0);
});

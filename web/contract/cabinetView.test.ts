// 未分專案的文件櫃 cabinetContent(組織設定的結構編輯、角色的文件存取範圍)與「沒讀到結構就不能編輯」。
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf } from "./serverHarness.ts";
import { cabinetContent } from "../src/server/cabinet.ts";
import { layoutHint, loadedCabinet } from "../src/sections/cabinet/layoutSource.ts";
import { orgMembers } from "../src/server/members.ts";

const URL_ = "/api/orgs/b/cabinet";
const layout = [{ id: "docs", label: "文件", path: "", tabs: [] }];

test("cabinetContent:未分專案的結構、文件、版本號", async () => {
  const a = make("b", { [URL_]: { layout, docs: [{ id: "DOC-1", section: "docs" }], layoutVersion: 3 } });
  const v: any = await cabinetContent();
  assert.deepEqual([v.layout, v.layoutVersion, v.docs.map((d: any) => d.tags)], [layout, 3, [[]]]);
  assert.ok(a.calls.includes("GET " + URL_));
  assert.deepEqual(loadedCabinet(v, "")?.layout, layout);
});

test("讀不到或回應沒有結構:丟錯,不當成空結構", async () => {
  make("b", { [URL_]: Object.assign(new Error("x"), { status: 500 }) });
  assert.equal(await statusOf(cabinetContent()), 500);
  make("b", { [URL_]: {} });
  assert.equal(await statusOf(cabinetContent()), 502);
});

test("編輯器:沒讀到、缺版本號、別的專案的結果,都不能編輯", () => {
  assert.equal(loadedCabinet(undefined, ""), undefined);
  assert.equal(loadedCabinet({ docs: [] }, ""), undefined);
  assert.equal(loadedCabinet({ layout }, ""), undefined);
  assert.equal(loadedCabinet({ layout, layoutVersion: 1, project: "PRJ-1" }, ""), undefined);
  assert.equal(loadedCabinet({ layout, layoutVersion: 0 }, "")?.layoutVersion, 0);
});

test("編輯結構只給組織管理員(和核心的 needOrgAdmin 一樣看 myRole),提示文字跟著換", async () => {
  make("b");
  assert.equal((await orgMembers()).canEdit, true);
  make("a");
  assert.equal((await orgMembers()).canEdit, false);
  assert.ok(layoutHint(true).includes("左下「編輯結構」"));
  assert.ok(!layoutHint(false).includes("編輯結構"));
});

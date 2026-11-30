// plugin office(src/modules/office):標題列的 3D 辦公室入口只在後端有辦公室外掛(而且找得到 office3d)時才有;
// 沒有外掛(雲端 server)時路由是 403/404,view 回不可用、不丟錯,plugin 移除後 adapter 回到原樣
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf } from "./serverHarness.ts";
import office from "../src/modules/office/index.ts";
import { viewerUrl } from "../src/modules/office/view.ts";
import { hasPlugin, pluginMounted, pluginToolbar, pluginViews, setPlugins } from "../src/modules/registry.ts";

const STATE = "/api/orgs/b/office/state";

test("plugin 登記:view office_link、標題列元件各一個,不加分頁;moduleId 是 office", () => {
  setPlugins([office]);
  assert.deepEqual([Object.keys(pluginViews()), pluginToolbar().length, hasPlugin("office"), office.moduleId, office.tabs], [["office_link"], 1, true, "office", undefined]);
  setPlugins([]);
});

test("後端有辦公室外掛且 available:入口網址在這個組織底下(用登入 cookie 開的靜態頁)", async () => {
  setPlugins([office]);
  const a = make("b", { [STATE]: { available: true, viewerCount: 0 } });
  assert.deepEqual(await a.adapter.get("/api/view/office_link"), { available: true, url: "/api/orgs/b/office/files/viewer/" });
  assert.ok(a.calls.includes("GET " + STATE));
  assert.equal(viewerUrl("a b/c"), "/api/orgs/a%20b%2Fc/office/files/viewer/"); // 組織 id 要編碼
  setPlugins([]);
});

test("外掛在但找不到 office3d(available=false)、或外掛沒編進來(403/404)、或讀不到:不可用、不丟錯", async () => {
  setPlugins([office]);
  const none = { available: false, url: "" };
  assert.deepEqual(await make("b", { [STATE]: { available: false, error: "x" } }).adapter.get("/api/view/office_link"), none);
  assert.deepEqual(await make("b", { [STATE]: { viewerCount: 0 } }).adapter.get("/api/view/office_link"), none); // 沒有 available 欄位(舊後端)
  for (const status of [403, 404, 500]) {
    const err = Object.assign(new Error("nope"), { status });
    assert.deepEqual(await make("b", { [STATE]: err }).adapter.get("/api/view/office_link"), none, String(status));
  }
  setPlugins([]);
});

test("plugin 移除(沒有 modules/office/):沒有 view、沒有標題列元件,其他 plugin 不受影響", async () => {
  setPlugins([]);
  assert.equal(await statusOf(make("b").adapter.get("/api/view/office_link")), 404);
  assert.deepEqual([pluginToolbar(), hasPlugin("office")], [[], false]);
  assert.ok(pluginMounted("infrastructure.gcp", () => false)); // 沒有 plugin 管它:不擋
});

// plugin office(src/modules/office):標題列的 3D 辦公室入口只在後端有辦公室外掛(而且找得到 office3d)時才有;
// 沒有外掛(雲端 server)時路由是 403/404,回不可用、不丟錯;plugin 移除後沒有標題列元件
import { test } from "node:test";
import assert from "node:assert/strict";
import { make } from "./serverHarness.ts";
import office from "../src/modules/office/index.ts";
import { officeLink, viewerUrl } from "../src/modules/office/api.ts";
import { hasPlugin, pluginMounted, pluginToolbar, setPlugins } from "../src/modules/registry.ts";

const STATE = "/api/orgs/b/office/state";

test("plugin 登記:標題列元件一個,不加分頁;moduleId 是 office", () => {
  setPlugins([office]);
  assert.deepEqual([pluginToolbar().length, hasPlugin("office"), office.moduleId, office.tabs], [1, true, "office", undefined]);
  setPlugins([]);
});

test("後端有辦公室外掛且 available:入口網址在這個組織底下(用登入 cookie 開的靜態頁)", async () => {
  const a = make("b", { [STATE]: { available: true, viewerCount: 0 } });
  assert.deepEqual(await officeLink(), { available: true, url: "/api/orgs/b/office/files/viewer/" });
  assert.ok(a.calls.includes("GET " + STATE));
  assert.equal(viewerUrl("a b/c"), "/api/orgs/a%20b%2Fc/office/files/viewer/"); // 組織 id 要編碼
});

test("外掛在但找不到 office3d(available=false)、或外掛沒編進來(403/404)、或讀不到:不可用、不丟錯", async () => {
  const none = { available: false, url: "" };
  make("b", { [STATE]: { available: false, error: "x" } });
  assert.deepEqual(await officeLink(), none);
  make("b", { [STATE]: { viewerCount: 0 } });
  assert.deepEqual(await officeLink(), none); // 沒有 available 欄位(舊後端)
  for (const status of [403, 404, 500]) {
    make("b", { [STATE]: Object.assign(new Error("nope"), { status }) });
    assert.deepEqual(await officeLink(), none, String(status));
  }
});

test("plugin 移除(沒有 modules/office/):沒有標題列元件", () => {
  setPlugins([]);
  assert.deepEqual([pluginToolbar(), hasPlugin("office")], [[], false]);
  assert.ok(pluginMounted("infrastructure.gcp", () => false)); // 沒有 plugin 管它:不擋
});

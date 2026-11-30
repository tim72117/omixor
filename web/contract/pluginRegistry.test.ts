// 前端 plugin 登錄(src/modules/registry.ts):用注入的假 plugin 測;adapter 接上 registry 的行為
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf } from "./serverHarness.ts";
import gcp from "../src/modules/gcp/index.ts";
import { hasPlugin, pluginActions, pluginMounted, pluginTabs, pluginViews, pluginWrites, setPlugins, tabId, type WebPlugin } from "../src/modules/registry.ts";
import { backendHas, setCapabilities } from "../src/server/scope.ts";

const Nothing = () => null;
const fake: WebPlugin = {
  id: "fake",
  moduleId: "fakemod",
  views: { fake_list: async (call) => ({ org: await call.orgId() }) },
  actions: { fake_read: async (args) => ({ echo: args.x }), fake_save: async (args, call) => call.post("/fake", args) },
  writes: ["fake_save"],
  tabs: [{ section: "infrastructure", key: "infrastructure.fake", label: "Fake", component: Nothing }],
};

test("view、action 查得到;writes 併進去(讀取的 action 不算寫入);沒登記的名稱仍是 404", async () => {
  setPlugins([fake]);
  const a = make("a", { "/fake": { id: "saved" } });
  assert.deepEqual(await a.adapter.get("/api/view/fake_list"), { org: "a" });
  assert.deepEqual(await a.adapter.post("/api/action/fake_read", { x: 1 }), { data: { echo: 1 }, write: false });
  const w = await a.adapter.post("/api/tool/fake_save", { y: 2 });
  assert.deepEqual([w.write, a.calls.at(-1)], [true, 'POST /api/orgs/a/fake {"y":2}']);
  assert.equal(await statusOf(a.adapter.get("/api/view/nothing_here")), 404);
  assert.equal(await statusOf(a.adapter.post("/api/action/nothing_here", {})), 404);
  assert.deepEqual([Object.keys(pluginViews()), Object.keys(pluginActions()), pluginWrites(), hasPlugin("fake"), hasPlugin("gcp")], [["fake_list"], ["fake_read", "fake_save"], ["fake_save"], true, false]);
});

test("plugin 的 view 優先於內建的空清單", async () => {
  setPlugins([{ id: "p", moduleId: "m", views: { alerts: async () => [{ id: "real" }] } }]);
  assert.deepEqual(await make("a").adapter.get("/api/view/alerts"), [{ id: "real" }]);
  setPlugins([]);
  assert.deepEqual(await make("a").adapter.get("/api/view/alerts"), []);
});

test("分頁:依頁面過濾;模組沒掛上就不算掛上;後端能力清單照常判斷", () => {
  setPlugins([fake]);
  assert.deepEqual(pluginTabs("infrastructure").map(tabId), ["fake"]);
  assert.deepEqual(pluginTabs("settings"), []);
  const has = (ids: string[]) => (id: string) => ids.includes(id);
  assert.ok(pluginMounted("infrastructure.fake", has(["fakemod"])));
  assert.ok(!pluginMounted("infrastructure.fake", has(["integrations"])));
  assert.ok(pluginMounted("infrastructure.servers", has([]))); // 不是 plugin 的分頁不受影響
  setCapabilities({ sections: ["infrastructure"], devTabs: [], tabs: { infrastructure: ["servers"] } });
  assert.ok(!backendHas("infrastructure.fake"));
  setCapabilities(undefined);
});

test("重複登記的 id、view、action、分頁 key 丟錯", () => {
  assert.throws(() => setPlugins([fake, fake]));
  assert.throws(() => setPlugins([fake, { id: "other", moduleId: "m", views: { fake_list: async () => 1 } }]));
  assert.throws(() => setPlugins([fake, { id: "other", moduleId: "m", tabs: fake.tabs }]));
  setPlugins([]);
});

test("plugin 移除:登錄是空的,adapter 和原本一樣(gcp 的 view、action 404),分頁清單不含它", async () => {
  setPlugins([]);
  const a = make("b");
  assert.equal(await statusOf(a.adapter.get("/api/view/gcp")), 404);
  assert.equal(await statusOf(a.adapter.post("/api/action/gcp_settings", { project: "p" })), 404);
  assert.deepEqual(pluginTabs("infrastructure"), []);
  assert.ok(pluginMounted("infrastructure.gcp", () => false)); // 沒有 plugin 管它:不擋(分頁不在清單裡,不會畫)
  setPlugins([gcp]);
  assert.deepEqual(pluginTabs("infrastructure").map(tabId), ["gcp"]);
  assert.ok(!pluginMounted("infrastructure.gcp", () => false));
  assert.ok(pluginMounted("infrastructure.gcp", (id) => id === "integrations"));
  assert.ok((await make("b").adapter.post("/api/action/gcp_settings", { project: "p" })).write);
  setPlugins([]);
});

test("console(沒有 capabilities):gcp 分頁仍被 MODULE 規則擋;plugin 的 writes 不影響內建", () => {
  setPlugins([gcp]);
  // console 的 modules 不列 integrations
  assert.ok(!pluginMounted("infrastructure.gcp", (id) => ["runner"].includes(id)));
  assert.ok(backendHas("infrastructure.gcp")); // console 沒有能力清單 = 全部有,擋的是模組
  setPlugins([]);
});

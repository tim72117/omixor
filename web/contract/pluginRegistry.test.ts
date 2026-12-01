// 前端 plugin 登錄(src/modules/registry.ts):用注入的假 plugin 測分頁、模組、憑證種類
import { test } from "node:test";
import assert from "node:assert/strict";
import gcp from "../src/modules/gcp/index.ts";
import { hasPlugin, pluginCredentialKind, pluginMounted, pluginTabs, setPlugins, tabId, type WebPlugin } from "../src/modules/registry.ts";
import { backendHas, setCapabilities } from "../src/server/scope.ts";

const Nothing = () => null;
const fake: WebPlugin = {
  id: "fake",
  moduleId: "fakemod",
  tabs: [{ section: "infrastructure", key: "infrastructure.fake", label: "Fake", component: Nothing }],
  credentialKinds: [{ kind: "fake", label: "Fake", method: "bearer" }],
};

test("登記的 plugin 與憑證種類查得到", () => {
  setPlugins([fake]);
  assert.deepEqual([hasPlugin("fake"), hasPlugin("gcp"), pluginCredentialKind("fake")?.label, pluginCredentialKind("nope")], [true, false, "Fake", undefined]);
  setPlugins([]);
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

test("重複登記的 id、分頁 key、憑證種類丟錯", () => {
  assert.throws(() => setPlugins([fake, fake]));
  assert.throws(() => setPlugins([fake, { id: "other", moduleId: "m", tabs: fake.tabs }]));
  assert.throws(() => setPlugins([fake, { id: "other", moduleId: "m", credentialKinds: fake.credentialKinds }]));
  setPlugins([]);
});

test("plugin 移除:分頁清單不含它;gcp 分頁照模組判斷", () => {
  setPlugins([]);
  assert.deepEqual(pluginTabs("infrastructure"), []);
  assert.ok(pluginMounted("infrastructure.gcp", () => false)); // 沒有 plugin 管它:不擋(分頁不在清單裡,不會畫)
  setPlugins([gcp]);
  assert.deepEqual(pluginTabs("infrastructure").map(tabId), ["gcp"]);
  assert.ok(!pluginMounted("infrastructure.gcp", () => false));
  assert.ok(!pluginMounted("infrastructure.gcp", (id) => ["runner"].includes(id)));
  assert.ok(pluginMounted("infrastructure.gcp", (id) => id === "integrations"));
  assert.ok(backendHas("infrastructure.gcp")); // 還沒讀到能力清單 = 全部有,擋的是模組
  setPlugins([]);
});

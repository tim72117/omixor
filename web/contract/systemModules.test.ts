// 功能開關的 modules 來自核心 GET /api/modules(不是從功能清單猜的):編進來的 plugin 分頁要顯示得出來。
// 回歸:只回 integrations 時,粉絲專頁、旁白、訪客、Jira 的分頁全部消失。伺服器端(瀏覽器能讀 /api/modules)見 server/webui_modules_list_test.go。
import { test } from "node:test";
import assert from "node:assert/strict";
import { make } from "./serverHarness.ts";
import facebook from "../src/modules/facebook/index.ts";
import jira from "../src/modules/jira/index.ts";
import office from "../src/modules/office/index.ts";
import visitors from "../src/modules/visitors/index.ts";
import voice from "../src/modules/voice/index.ts";
import { flagsOf } from "../src/featureFlags.ts";
import { systemView } from "../src/server/system.ts";
import { pluginToolbar, setPlugins } from "../src/modules/registry.ts";

const tabs = ["automation.facebook", "development.jira", "monitoring.visitors", "pipelines.voice"];
const features = tabs.flatMap((key) => [key.split(".")[0], key]).map((key) => ({ key, parent: key.includes(".") ? key.split(".")[0] : "", enabled: true, on: true }));

async function flags(ids: string[]) {
  const a = make("b", { "/api/orgs/b/system": { features }, "/api/modules": ids.map((id) => ({ id, name: id })) });
  const v = await systemView();
  assert.deepEqual(v.modules, ids);
  assert.ok(a.calls.includes("GET /api/modules"));
  return flagsOf(v);
}

test("編進來的模組:分頁與頁面都顯示;沒編進來的不顯示", async () => {
  setPlugins([facebook, jira, visitors, voice, office]);
  const all = await flags(["facebook", "jira", "visitors", "voice"]);
  assert.deepEqual(tabs.filter((k) => !all.enabled(k)), []);
  assert.ok(all.visible("pipelines") && all.visible("monitoring"));
  const none = await flags([]);
  assert.deepEqual(tabs.filter((k) => none.enabled(k)), []);
  setPlugins([]);
});

test("標題列:沒掛上辦公室模組就不畫它的按鈕(不會去讀 office/state)", () => {
  setPlugins([office]);
  assert.equal(pluginToolbar((id) => id === "integrations").length, 0);
  assert.equal(pluginToolbar((id) => id === "office").length, 1);
  setPlugins([]);
});

// 空頁面規則(src/features.ts 的 flagsOf):有登記分頁的頁面,沒有任何分頁開著就不在導覽出現
import { test } from "node:test";
import assert from "node:assert/strict";
import { flagsOf } from "../src/featureFlags.ts";
import type { FeatureState, SystemView } from "../src/features.ts";
import { setPlugins } from "../src/modules/registry.ts";
import { setCapabilities } from "../src/server/scope.ts";

const f = (key: string, enabled: boolean, parent?: string): FeatureState => ({ key, name: key, description: "", parent, experimental: false, default: true, enabled, on: enabled, changed: false });
const view = (features: FeatureState[], extra: Partial<SystemView> = {}): SystemView => ({ features, saved: true, canEdit: false, source: "core", error: "", alwaysOn: [], notice: { seq: 0, text: "" }, ...extra });

test("頁面的分頁全沒開:導覽不顯示;有分頁開著才顯示;沒有分頁的頁面不受影響", () => {
  setPlugins([]);
  setCapabilities(undefined);
  // 只有核心(外掛分頁不存在):pipelines 的分頁都是實驗、系統層沒開放
  const core = flagsOf(view([f("pipelines", false), f("pipelines.runs", false, "pipelines"), f("help", true), f("incidents", true), f("incidents.list", true, "incidents")]));
  assert.equal(core.visible("pipelines"), false);
  assert.equal(core.visible("help"), true);
  assert.equal(core.visible("incidents"), true);
  // 預設組合:外掛的分頁開著 → 頁面顯示
  const full = flagsOf(view([f("pipelines", true), f("pipelines.runs", false, "pipelines"), f("pipelines.voice", true, "pipelines")]));
  assert.equal(full.visible("pipelines"), true);
  // 核心說頁面開、但分頁全被系統層擋掉(serverFeatures)→ 仍不顯示
  const blocked = flagsOf(view([f("pipelines", true), f("pipelines.voice", true, "pipelines")], { serverFeatures: { "pipelines.voice": false } }));
  assert.equal(blocked.visible("pipelines"), false);
  // 設定、系統永遠顯示
  assert.equal(core.visible("settings"), true);
  assert.equal(core.visible("system"), true);
});

test("plugin 的分頁沒掛上後端模組時,只剩它的頁面也不顯示", () => {
  setCapabilities(undefined);
  setPlugins([{ id: "v", moduleId: "visitors", tabs: [{ section: "monitoring", key: "monitoring.visitors", label: "V", component: () => null }] }]);
  const v = view([f("monitoring", true), f("monitoring.visitors", true, "monitoring")], { modules: [] });
  assert.equal(flagsOf(v).visible("monitoring"), false);
  assert.equal(flagsOf(view(v.features, { modules: ["visitors"] })).visible("monitoring"), true);
  setPlugins([]);
});

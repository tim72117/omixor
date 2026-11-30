// plugin visitors(src/modules/visitors):view / action → 核心 REST 的轉換、憑證種類(通用憑證卡片的 method 與標籤)、
// plugin 移除時分頁與動作都消失、監控頁的分頁清單(沒有 plugin 時其他分頁照舊)
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf } from "./serverHarness.ts";
import visitors from "../src/modules/visitors/index.ts";
import { pluginCredentialKind, pluginMounted, pluginTabs, pluginViews, pluginWrites, setPlugins, tabId } from "../src/modules/registry.ts";
import { credentialBody, credentialInputLabel, credentialLabel } from "../src/server/credentials.ts";
import { monitoringTabs } from "../src/sections/monitoring/tabs.ts";
import { backendHas, setCapabilities } from "../src/server/scope.ts";

const V = "/api/orgs/b/integrations/visitors";
const CRED = "/api/orgs/b/integrations/credentials";

test("view:設定、憑證狀態、canEdit;憑證設好且有網址才算 configured;讀不到設定不丟錯", async () => {
  setPlugins([visitors]);
  const ok = make("b", { [V + "/settings"]: { baseUrl: "https://site.example.com", name: "Evoleap", saved: true }, [CRED]: [{ kind: "visitors", configured: true, account: "site.example.com", method: "bearer" }] });
  const v = (await ok.adapter.get("/api/view/visitors")) as any;
  assert.deepEqual([v.settings, v.credential.account, v.canEdit, v.configured, v.error], [{ baseUrl: "https://site.example.com", name: "Evoleap" }, "site.example.com", true, true, null]);
  // 沒有憑證:不算設好(畫面顯示設定步驟);成員 a 組織 canEdit = false
  const noCred = make("a", { "/api/orgs/a/integrations/visitors/settings": { baseUrl: "https://site.example.com", name: "" }, "/api/orgs/a/integrations/credentials": [{ kind: "github", configured: true }] });
  const n = (await noCred.adapter.get("/api/view/visitors")) as any;
  assert.deepEqual([n.configured, n.canEdit, n.credential], [false, false, { kind: "visitors", configured: false }]);
  // 設定讀失敗:error 放進 view,其他欄位仍有預設
  const bad = make("b", { [V + "/settings"]: new Error("boom") });
  const e = (await bad.adapter.get("/api/view/visitors")) as any;
  assert.deepEqual([e.settings, e.configured, /boom/.test(e.error)], [{ baseUrl: "", name: "" }, false, true]);
  setPlugins([]);
});

test("動作:site_visitors 是讀取(範圍、refresh 進 query,其他參數丟掉);visitors_settings 是寫入、只送 baseUrl 與 name", async () => {
  setPlugins([visitors]);
  const a = make("b", { [V + "/overview"]: { users: 1 }, [V + "/overview?range=7d"]: { users: 7 }, [V + "/overview?range=all&refresh=1"]: { users: 9 } });
  const plain = await a.adapter.post("/api/action/site_visitors", {});
  assert.deepEqual([plain.write, plain.data], [false, { users: 1 }]);
  assert.deepEqual((await a.adapter.post("/api/action/site_visitors", { range: "7d", connection: "ignored" })).data, { users: 7 });
  assert.deepEqual((await a.adapter.post("/api/action/site_visitors", { range: "all", refresh: true })).data, { users: 9 });
  assert.ok(a.calls.includes("GET " + V + "/overview?range=all&refresh=1"));
  const save = await a.adapter.post("/api/action/visitors_settings", { baseUrl: "https://s.example.com", name: "S", junk: 1, token: "LEAK" });
  assert.equal(save.write, true);
  assert.deepEqual(a.calls.filter((c) => c.startsWith("POST")), ['POST ' + V + '/settings {"baseUrl":"https://s.example.com","name":"S"}']);
  assert.deepEqual(pluginWrites(), ["visitors_settings"]);
  setPlugins([]);
});

test("憑證:通用的 org_credential_set 對 visitors 送 bearer 與 token;標籤與輸入說明來自 plugin;只回狀態", async () => {
  setPlugins([visitors]);
  const a = make("b", { [CRED + "/visitors"]: { kind: "visitors", method: "bearer", configured: true, account: "site.example.com", token: "LEAK" } });
  const r = await a.adapter.post("/api/action/org_credential_set", { kind: "visitors", token: "  adm_x  ", serviceAccountJson: "ignored" });
  assert.deepEqual([r.write, r.data], [true, { kind: "visitors", method: "bearer", configured: true, account: "site.example.com" }]);
  assert.ok(a.calls.includes(`POST ${CRED}/visitors {"method":"bearer","token":"adm_x"}`));
  assert.ok(!JSON.stringify(r).includes("LEAK"));
  for (const name of ["org_credential_delete", "org_credential_test"]) assert.equal((await make("b", { [`${CRED}/visitors/${name.endsWith("delete") ? "delete" : "test"}`]: { kind: "visitors", configured: false } }).adapter.post("/api/action/" + name, { kind: "visitors" })).write, true);
  assert.deepEqual(credentialBody("visitors", { token: "t" }), { method: "bearer", token: "t" });
  assert.deepEqual([credentialLabel("visitors"), credentialLabel("github"), credentialLabel("gcp"), credentialInputLabel("visitors"), credentialInputLabel("gcp")], ["網站後台", "GitHub", "Google Cloud", "管理員 API token(Bearer)", "服務帳戶金鑰(JSON)"]);
  assert.equal(pluginCredentialKind("visitors")?.method, "bearer");
  setPlugins([]);
});

test("plugin 移除:分頁、view、action、憑證種類都沒有(不認得的種類 400、view 與 action 404),監控頁沒有分頁", async () => {
  setPlugins([]);
  assert.deepEqual(pluginTabs("monitoring"), []);
  assert.deepEqual(monitoringTabs(), []);
  assert.ok(!("visitors" in pluginViews()));
  const a = make("b");
  assert.equal(await statusOf(a.adapter.get("/api/view/visitors")), 404);
  assert.equal(await statusOf(a.adapter.post("/api/action/site_visitors", {})), 404);
  assert.equal(await statusOf(a.adapter.post("/api/action/visitors_settings", { baseUrl: "https://x.example.com" })), 404);
  assert.equal(await statusOf(a.adapter.post("/api/action/org_credential_set", { kind: "visitors", token: "t" })), 400);
  assert.equal(pluginCredentialKind("visitors"), undefined);
  assert.equal(credentialLabel("visitors"), "visitors");
  assert.ok(!a.calls.some((c) => c.includes("visitors")), "不該送出任何請求");
});

test("plugin 在:監控頁多一個分頁 visitors(有圖示);後端模組沒掛上或能力清單沒有就不算", () => {
  setPlugins([visitors]);
  assert.deepEqual(pluginTabs("monitoring").map(tabId), ["visitors"]);
  assert.deepEqual(monitoringTabs().map((t) => t.id), ["visitors"]);
  assert.deepEqual(monitoringTabs().at(-1), { id: "visitors", title: "網站訪客", icon: "person.3" });
  assert.deepEqual(pluginTabs("infrastructure"), []);
  assert.ok(pluginMounted("monitoring.visitors", (id) => id === "visitors"));
  assert.ok(!pluginMounted("monitoring.visitors", (id) => id === "integrations"));
  // server:能力清單有 monitoring 區段與 visitors 分頁才有;其他分頁(後端沒有)不算
  setCapabilities({ sections: ["monitoring"], devTabs: [], tabs: { monitoring: ["visitors"] } });
  assert.ok(backendHas("monitoring.visitors") && !backendHas("monitoring.alerts"));
  setCapabilities({ sections: ["infrastructure"], devTabs: [], tabs: {} });
  assert.ok(!backendHas("monitoring.visitors"));
  setCapabilities(undefined);
  setPlugins([]);
});

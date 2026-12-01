// plugin visitors(src/modules/visitors):api.ts → 核心 REST、憑證種類(通用憑證卡片的 method 與標籤)、
// plugin 移除時分頁與憑證種類都消失、監控頁的分頁清單(沒有 plugin 時其他分頁照舊)
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf } from "./serverHarness.ts";
import visitors from "../src/modules/visitors/index.ts";
import { pluginCredentialKind, pluginMounted, pluginTabs, setPlugins, tabId } from "../src/modules/registry.ts";
import { saveVisitorsSettings, siteVisitors, visitorsView } from "../src/modules/visitors/api.ts";
import { credentialBody, credentialInputLabel, credentialLabel, deleteCredential, setCredential, testCredential } from "../src/server/credentials.ts";
import { monitoringTabs } from "../src/sections/monitoring/tabs.ts";
import { backendHas, setCapabilities } from "../src/server/scope.ts";

const V = "/api/orgs/b/integrations/visitors";
const CRED = "/api/orgs/b/integrations/credentials";

test("設定與狀態:憑證狀態、canEdit;憑證設好且有網址才算 configured;讀不到設定不丟錯", async () => {
  make("b", { [V + "/settings"]: { baseUrl: "https://site.example.com", name: "Evoleap", saved: true }, [CRED]: [{ kind: "visitors", configured: true, account: "site.example.com", method: "bearer" }] });
  const v = await visitorsView();
  assert.deepEqual([v.settings, v.credential.account, v.canEdit, v.configured, v.error], [{ baseUrl: "https://site.example.com", name: "Evoleap" }, "site.example.com", true, true, null]);
  // 沒有憑證:不算設好(畫面顯示設定步驟);成員 a 組織 canEdit = false
  make("a", { "/api/orgs/a/integrations/visitors/settings": { baseUrl: "https://site.example.com", name: "" }, "/api/orgs/a/integrations/credentials": [{ kind: "github", configured: true }] });
  const n = await visitorsView();
  assert.deepEqual([n.configured, n.canEdit, n.credential], [false, false, { kind: "visitors", configured: false }]);
  // 設定讀失敗:error 放進結果,其他欄位仍有預設
  make("b", { [V + "/settings"]: new Error("boom") });
  const e = await visitorsView();
  assert.deepEqual([e.settings, e.configured, /boom/.test(e.error!)], [{ baseUrl: "", name: "" }, false, true]);
});

test("統計是讀取(範圍、refresh 進 query);改設定是寫入、只送 baseUrl 與 name", async () => {
  const a = make("b", { [V + "/overview"]: { users: 1 }, [V + "/overview?range=7d"]: { users: 7 }, [V + "/overview?range=all&refresh=1"]: { users: 9 } });
  assert.deepEqual(await siteVisitors(""), { users: 1 });
  assert.deepEqual(await siteVisitors("7d"), { users: 7 });
  assert.deepEqual(await siteVisitors("all", true), { users: 9 });
  assert.ok(a.calls.includes("GET " + V + "/overview?range=all&refresh=1"));
  assert.equal(a.writes(), 0);
  await saveVisitorsSettings({ baseUrl: "https://s.example.com", name: "S", junk: 1, token: "LEAK" } as any);
  assert.equal(a.writes(), 1);
  assert.deepEqual(a.posts(), ['POST ' + V + '/settings {"baseUrl":"https://s.example.com","name":"S"}']);
});

test("憑證:通用的寫入對 visitors 送 bearer 與 token;標籤與輸入說明來自 plugin;只回狀態", async () => {
  setPlugins([visitors]);
  const a = make("b", { [CRED + "/visitors"]: { kind: "visitors", method: "bearer", configured: true, account: "site.example.com", token: "LEAK" } });
  const r = await setCredential("visitors", { token: "  adm_x  ", serviceAccountJson: "ignored" });
  assert.deepEqual([a.writes(), r], [1, { kind: "visitors", method: "bearer", configured: true, account: "site.example.com" }]);
  assert.ok(a.calls.includes(`POST ${CRED}/visitors {"method":"bearer","token":"adm_x"}`));
  assert.ok(!JSON.stringify(r).includes("LEAK"));
  for (const [write, path] of [[deleteCredential, "delete"], [testCredential, "test"]] as const) {
    const w = make("b", { [`${CRED}/visitors/${path}`]: { kind: "visitors", configured: false } });
    await write("visitors");
    assert.equal(w.writes(), 1);
  }
  assert.deepEqual(credentialBody("visitors", { token: "t" }), { method: "bearer", token: "t" });
  assert.deepEqual([credentialLabel("visitors"), credentialLabel("github"), credentialLabel("gcp"), credentialInputLabel("visitors"), credentialInputLabel("gcp")], ["網站後台", "GitHub", "Google Cloud", "管理員 API token(Bearer)", "服務帳戶金鑰(JSON)"]);
  assert.equal(pluginCredentialKind("visitors")?.method, "bearer");
  setPlugins([]);
});

test("plugin 移除:分頁、憑證種類都沒有(不認得的種類 400),監控頁沒有分頁", async () => {
  setPlugins([]);
  assert.deepEqual(pluginTabs("monitoring"), []);
  assert.deepEqual(monitoringTabs(), []);
  const a = make("b");
  assert.equal(await statusOf(setCredential("visitors", { token: "t" })), 400);
  assert.equal(pluginCredentialKind("visitors"), undefined);
  assert.equal(credentialLabel("visitors"), "visitors");
  assert.equal(a.calls.length, 0, "不該送出任何請求");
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

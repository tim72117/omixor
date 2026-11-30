// plugin jira(src/modules/jira):view / action → 核心 REST 的轉換、憑證種類(method 依輸入判斷)、多頁匯入的純邏輯、
// plugin 移除時分頁與動作都消失(開發進度的分頁清單只剩內建)
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf } from "./serverHarness.ts";
import jira from "../src/modules/jira/index.ts";
import { pluginCredentialKind, pluginMounted, pluginTabs, pluginViews, pluginWrites, setPlugins, tabId } from "../src/modules/registry.ts";
import { credentialBody, credentialLabel } from "../src/server/credentials.ts";
import { addPage, credentialMethod, emptyTotals, GAP_MS, isCloudURL, nextRequest, sameBase } from "../src/modules/jira/model.ts";
import { BUILTIN_IDS, devTabIds } from "../src/sections/development/tabs.ts";
import { backendHas, setCapabilities } from "../src/server/scope.ts";

const J = "/api/orgs/b/integrations/jira";
const CRED = "/api/orgs/b/integrations/credentials";

test("view:設定、憑證狀態、canEdit 對成舊畫面用的欄位;讀不到設定不丟錯", async () => {
  setPlugins([jira]);
  const ok = make("b", { [J + "/settings"]: { baseUrl: "https://acme.atlassian.net", email: "me@acme.test", isCloud: true, saved: true }, [CRED]: [{ kind: "jira", configured: true, method: "basic", account: "Boss" }] });
  const v = (await ok.adapter.get("/api/view/jira")) as any;
  assert.deepEqual([v.configured, v.baseURL, v.email, v.cloud, v.auth, v.loggedIn, v.account, v.error, v.canEdit], [true, "https://acme.atlassian.net", "me@acme.test", true, "basic", true, "Boss", null, true]);
  // 沒設定、成員:未設定、不能改;憑證驗證失敗的訊息放進 error
  const none = make("a", {});
  const n = (await none.adapter.get("/api/view/jira")) as any;
  assert.deepEqual([n.configured, n.baseURL, n.loggedIn, n.canEdit, n.error], [false, "", false, false, null]);
  const bad = make("b", { [J + "/settings"]: { baseUrl: "https://j.test" }, [CRED]: [{ kind: "jira", configured: true, method: "pat", checkError: "Jira rejected the credential" }] });
  const b = (await bad.adapter.get("/api/view/jira")) as any;
  assert.deepEqual([b.auth, b.error], ["bearer", "Jira rejected the credential"]);
  const boom = make("b", { [J + "/settings"]: new Error("boom") });
  const e = (await boom.adapter.get("/api/view/jira")) as any;
  assert.deepEqual([e.configured, /boom/.test(e.error)], [false, true]);
  setPlugins([]);
});

test("jira_setup:先存設定、有 token 再存憑證(email 有給 = basic 的 email:token,沒給 = pat);回傳不帶輸入", async () => {
  setPlugins([jira]);
  const cloud = make("b", { [CRED + "/jira"]: { kind: "jira", configured: true } });
  const r = await cloud.adapter.post("/api/action/jira_setup", { baseURL: "acme.atlassian.net", email: " me@acme.test ", token: " tok-123 ", extra: 1 });
  assert.deepEqual([r.write, r.data], [true, { ok: true }]);
  assert.deepEqual(cloud.calls.filter((c) => c.startsWith("POST")), [
    `POST ${J}/settings {"baseUrl":"acme.atlassian.net","email":"me@acme.test"}`,
    `POST ${CRED}/jira {"method":"basic","token":"me@acme.test:tok-123"}`,
  ]);
  assert.ok(!JSON.stringify(r).includes("tok-123"));
  const dc = make("b", {});
  await dc.adapter.post("/api/action/jira_setup", { baseURL: "https://jira.corp.test", email: "", token: "PersonalTokenValue" });
  assert.deepEqual(dc.calls.filter((c) => c.startsWith("POST")), [`POST ${J}/settings {"baseUrl":"https://jira.corp.test"}`, `POST ${CRED}/jira {"method":"pat","token":"PersonalTokenValue"}`]);
  // 沒給 token:只存設定
  const only = make("b", {});
  await only.adapter.post("/api/action/jira_setup", { baseURL: "https://jira.corp.test", token: "  " });
  assert.deepEqual(only.calls.filter((c) => c.startsWith("POST")), [`POST ${J}/settings {"baseUrl":"https://jira.corp.test"}`]);
  // 設定被核心拒絕(例如 http):不會繼續存憑證
  const refused = make("b", { [J + "/settings"]: Object.assign(new Error("baseUrl must use https"), { status: 400 }) });
  assert.equal(await statusOf(refused.adapter.post("/api/action/jira_setup", { baseURL: "http://x.test", token: "t" })), 400);
  assert.ok(!refused.calls.some((c) => c.includes("/credentials/")));
  setPlugins([]);
});

test("jira_projects 是讀取;jira_import 是寫入、只送白名單的欄位", async () => {
  setPlugins([jira]);
  const a = make("b", { [J + "/projects"]: [{ key: "EDU", name: "教評" }], [J + "/import"]: { created: 2, more: false } });
  const p = await a.adapter.post("/api/action/jira_projects", {});
  assert.deepEqual([p.write, p.data], [false, [{ key: "EDU", name: "教評" }]]);
  const i = await a.adapter.post("/api/action/jira_import", { projects: ["EDU"], includeClosed: true, max: 50, cursor: "c1", jql: "labels = a", token: "LEAK", junk: 1 });
  assert.deepEqual([i.write, i.data], [true, { created: 2, more: false }]);
  assert.deepEqual(a.calls.filter((c) => c.startsWith("POST")), [`POST ${J}/import {"projects":["EDU"],"jql":"labels = a","includeClosed":true,"max":50,"cursor":"c1"}`]);
  assert.deepEqual(pluginWrites(), ["jira_setup", "jira_import"]);
  setPlugins([]);
});

test("憑證:通用的 org_credential_set 對 jira 依 token 判斷 method(帶 : 是 basic);標籤來自 plugin", async () => {
  setPlugins([jira]);
  assert.deepEqual(credentialBody("jira", { token: " me@x.test:abc " }), { method: "basic", token: "me@x.test:abc" });
  assert.deepEqual(credentialBody("jira", { token: "PersonalToken" }), { method: "pat", token: "PersonalToken" });
  assert.equal(credentialLabel("jira"), "Jira");
  assert.equal(pluginCredentialKind("jira")?.kind, "jira");
  const a = make("b", { [CRED + "/jira"]: { kind: "jira", method: "pat", configured: true, token: "LEAK" } });
  const r = await a.adapter.post("/api/action/org_credential_set", { kind: "jira", token: "PersonalToken" });
  assert.ok(!JSON.stringify(r).includes("LEAK"));
  assert.ok(a.calls.includes(`POST ${CRED}/jira {"method":"pat","token":"PersonalToken"}`));
  setPlugins([]);
});

test("多頁匯入的純邏輯:加總、問題與警告上限、下一頁的游標(逾時沒有游標 = 同一個請求再來)、網址比對", () => {
  let t = emptyTotals();
  t = addPage(t, { created: 2, updated: 1, skipped: 3, comments: 5, images: 1, fetched: 6, total: 10, errors: [{ index: 0, link: "https://j.test/browse/EDU-9", error: "bad" }], more: true, nextCursor: "c1" });
  t = addPage(t, { created: 1, fetched: 4, fetchErrors: [{ key: "EDU-7", error: "x" }], warnings: ["EDU-1: only the first 200 comments were imported"] });
  assert.deepEqual([t.pages, t.created, t.updated, t.skipped, t.comments, t.images, t.fetched, t.total], [2, 3, 1, 3, 5, 1, 10, 10]);
  assert.deepEqual(t.problems, ["EDU-9:bad", "EDU-7:x"]);
  assert.equal(t.warnings.length, 1);
  const many = addPage(emptyTotals(), { errors: Array.from({ length: 50 }, (_, i) => ({ index: i, link: "l" + i, error: "e" })) });
  assert.equal(many.problems.length, 20);
  assert.deepEqual(nextRequest({ more: true, nextCursor: "c1" }), { cursor: "c1" });
  assert.deepEqual(nextRequest({ more: true, timedOut: true }), {});
  assert.equal(nextRequest({ more: false }), null);
  assert.equal(nextRequest({}), null);
  assert.ok(GAP_MS > 10_000, "要比後端閘門的 10 秒長");
  assert.ok(sameBase("https://Acme.atlassian.net/", "acme.atlassian.net") && sameBase("https://j.test/browse/EDU-1", "https://j.test"));
  assert.ok(!sameBase("https://a.test", "https://b.test"));
  assert.deepEqual([isCloudURL("https://acme.atlassian.net"), isCloudURL("jira.corp.test"), credentialMethod("a@b:c"), credentialMethod("tok")], [true, false, "basic", "pat"]);
});

test("plugin 在:開發進度多一個分頁 jira(圖示、模組 jira 沒掛上或能力清單沒有就不算);系統工作組織以外的組織也有", () => {
  setPlugins([jira]);
  assert.deepEqual(pluginTabs("development").map(tabId), ["jira"]);
  assert.deepEqual(devTabIds(), [...BUILTIN_IDS, "jira"]);
  assert.equal(pluginTabs("development")[0].icon, "square.and.arrow.down");
  assert.ok(pluginMounted("development.jira", (id) => id === "jira"));
  assert.ok(!pluginMounted("development.jira", (id) => id === "integrations"));
  setCapabilities({ sections: ["development"], devTabs: ["board", "issues"], tabs: {} });
  assert.ok(!backendHas("development.jira"));
  setCapabilities({ sections: ["development"], devTabs: ["board", "issues", "jira"], tabs: {} });
  assert.ok(backendHas("development.jira"));
  setCapabilities(undefined);
  setPlugins([]);
});

test("plugin 移除:分頁、view、action、憑證種類都沒有(view 與 action 404、不認得的憑證種類 400),開發進度只剩內建分頁", async () => {
  setPlugins([]);
  assert.deepEqual(pluginTabs("development"), []);
  assert.deepEqual(devTabIds(), ["board", "issues", "repos", "decisions"]);
  assert.ok(!("jira" in pluginViews()));
  const a = make("b");
  assert.equal(await statusOf(a.adapter.get("/api/view/jira")), 404);
  for (const name of ["jira_setup", "jira_projects", "jira_import"]) assert.equal(await statusOf(a.adapter.post("/api/action/" + name, {})), 404);
  assert.equal(await statusOf(a.adapter.post("/api/action/org_credential_set", { kind: "jira", token: "t" })), 400);
  assert.equal(pluginCredentialKind("jira"), undefined);
  assert.equal(credentialLabel("jira"), "jira");
  assert.ok(!a.calls.some((c) => c.includes("jira")), "不該送出任何請求");
});

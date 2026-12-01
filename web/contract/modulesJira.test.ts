// plugin jira(src/modules/jira):api.ts → 核心 REST、憑證種類(method 依輸入判斷)、多頁匯入的純邏輯、
// plugin 移除時分頁與憑證種類都消失(開發進度的分頁清單只剩內建)
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf } from "./serverHarness.ts";
import jira from "../src/modules/jira/index.ts";
import { pluginCredentialKind, pluginMounted, pluginTabs, setPlugins, tabId } from "../src/modules/registry.ts";
import { importJira, jiraProjects, jiraView, setupJira } from "../src/modules/jira/api.ts";
import { credentialBody, credentialLabel, setCredential } from "../src/server/credentials.ts";
import { addPage, credentialMethod, emptyTotals, GAP_MS, isCloudURL, nextRequest, sameBase } from "../src/modules/jira/model.ts";
import { BUILTIN_IDS, devTabIds } from "../src/sections/development/tabs.ts";
import { backendHas, setCapabilities } from "../src/server/scope.ts";

const J = "/api/orgs/b/integrations/jira";
const CRED = "/api/orgs/b/integrations/credentials";

test("設定與狀態:憑證狀態、canEdit;讀不到設定不丟錯", async () => {
  make("b", { [J + "/settings"]: { baseUrl: "https://acme.atlassian.net", email: "me@acme.test", isCloud: true, saved: true }, [CRED]: [{ kind: "jira", configured: true, method: "basic", account: "Boss" }] });
  const v = await jiraView();
  assert.deepEqual([v.configured, v.baseURL, v.email, v.cloud, v.auth, v.loggedIn, v.account, v.error, v.canEdit], [true, "https://acme.atlassian.net", "me@acme.test", true, "basic", true, "Boss", null, true]);
  // 沒設定、成員:未設定、不能改;憑證驗證失敗的訊息放進 error
  make("a", {});
  const n = await jiraView();
  assert.deepEqual([n.configured, n.baseURL, n.loggedIn, n.canEdit, n.error], [false, "", false, false, null]);
  make("b", { [J + "/settings"]: { baseUrl: "https://j.test" }, [CRED]: [{ kind: "jira", configured: true, method: "pat", checkError: "Jira rejected the credential" }] });
  const b = await jiraView();
  assert.deepEqual([b.auth, b.error], ["bearer", "Jira rejected the credential"]);
  make("b", { [J + "/settings"]: new Error("boom") });
  const e = await jiraView();
  assert.deepEqual([e.configured, /boom/.test(e.error!)], [false, true]);
});

test("連線設定:先存設定、有 token 再存憑證(email 有給 = basic 的 email:token,沒給 = pat);回傳不帶輸入", async () => {
  const cloud = make("b", { [CRED + "/jira"]: { kind: "jira", configured: true } });
  const r = await setupJira({ baseURL: "acme.atlassian.net", email: " me@acme.test ", token: " tok-123 " });
  assert.deepEqual([cloud.writes(), r], [1, undefined]);
  assert.deepEqual(cloud.posts(), [
    `POST ${J}/settings {"baseUrl":"acme.atlassian.net","email":"me@acme.test"}`,
    `POST ${CRED}/jira {"method":"basic","token":"me@acme.test:tok-123"}`,
  ]);
  const dc = make("b", {});
  await setupJira({ baseURL: "https://jira.corp.test", email: "", token: "PersonalTokenValue" });
  assert.deepEqual(dc.posts(), [`POST ${J}/settings {"baseUrl":"https://jira.corp.test"}`, `POST ${CRED}/jira {"method":"pat","token":"PersonalTokenValue"}`]);
  // 沒給 token:只存設定
  const only = make("b", {});
  await setupJira({ baseURL: "https://jira.corp.test", email: "", token: "  " });
  assert.deepEqual(only.posts(), [`POST ${J}/settings {"baseUrl":"https://jira.corp.test"}`]);
  // 設定被核心拒絕(例如 http):不會繼續存憑證
  const refused = make("b", { [J + "/settings"]: Object.assign(new Error("baseUrl must use https"), { status: 400 }) });
  assert.equal(await statusOf(setupJira({ baseURL: "http://x.test", email: "", token: "t" })), 400);
  assert.ok(!refused.calls.some((c) => c.includes("/credentials/")));
});

test("專案清單是讀取;匯入是寫入、只送白名單的欄位", async () => {
  const a = make("b", { [J + "/projects"]: [{ key: "EDU", name: "教評" }], [J + "/import"]: { created: 2, more: false } });
  assert.deepEqual(await jiraProjects(), [{ key: "EDU", name: "教評" }]);
  assert.equal(a.writes(), 0);
  const i = await importJira({ projects: ["EDU"], includeClosed: true, max: 50, cursor: "c1", jql: "labels = a", token: "LEAK", junk: 1 } as any);
  assert.deepEqual([a.writes(), i], [1, { created: 2, more: false }]);
  assert.deepEqual(a.posts(), [`POST ${J}/import {"projects":["EDU"],"jql":"labels = a","includeClosed":true,"max":50,"cursor":"c1"}`]);
});

test("憑證:通用的寫入對 jira 依 token 判斷 method(帶 : 是 basic);標籤來自 plugin", async () => {
  setPlugins([jira]);
  assert.deepEqual(credentialBody("jira", { token: " me@x.test:abc " }), { method: "basic", token: "me@x.test:abc" });
  assert.deepEqual(credentialBody("jira", { token: "PersonalToken" }), { method: "pat", token: "PersonalToken" });
  assert.equal(credentialLabel("jira"), "Jira");
  assert.equal(pluginCredentialKind("jira")?.kind, "jira");
  const a = make("b", { [CRED + "/jira"]: { kind: "jira", method: "pat", configured: true, token: "LEAK" } });
  const r = await setCredential("jira", { token: "PersonalToken" });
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

test("plugin 移除:分頁、憑證種類都沒有(不認得的憑證種類 400),開發進度只剩內建分頁", async () => {
  setPlugins([]);
  assert.deepEqual(pluginTabs("development"), []);
  assert.deepEqual(devTabIds(), ["board", "issues", "repos", "decisions"]);
  const a = make("b");
  assert.equal(await statusOf(setCredential("jira", { token: "t" })), 400);
  assert.equal(pluginCredentialKind("jira"), undefined);
  assert.equal(credentialLabel("jira"), "jira");
  assert.equal(a.calls.length, 0, "不該送出任何請求");
});

// plugin facebook(src/modules/facebook):api.ts → 核心 REST、發佈一定帶 confirm、憑證種類(通用憑證卡片的 method 與欄位)、
// plugin 移除時分頁與憑證種類都消失、AI 自動化頁的分頁清單(沒有 plugin 時其他分頁照舊)、畫面用的純函式
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf } from "./serverHarness.ts";
import facebook from "../src/modules/facebook/index.ts";
import {
  cancelScheduled, deleteDraft, facebookView, fbDrafts, fbInsights, fbPages, fbPosts, fbScheduled, finishFacebookConnect, publishDraft, resolveDraft, saveDraft, saveFacebookSettings, startFacebookConnect,
} from "../src/modules/facebook/api.ts";
import { fromDraft, loaded, syncDraft } from "../src/modules/facebook/draftSync.ts";
import {
  attachmentId, connectErrorText, metaDialogUrl, draftTitle, freshNotice, isoToLocalInput, localInputToIso, metricStatusLabel, metricValue, scheduleProblem, resolveDialog, scheduleDue, unlinkedSchedule, MAX_LEAD_MS, MIN_LEAD_MS,
} from "../src/modules/facebook/model.ts";
import { pluginCredentialKind, pluginMounted, pluginTabs, setPlugins, tabId } from "../src/modules/registry.ts";
import { credentialBody, credentialField, credentialInputLabel, credentialLabel, credentialPlaceholder, setCredential } from "../src/server/credentials.ts";
import { automationFeatureKey, automationTabs, BUILTIN_TABS, isPluginTab } from "../src/sections/automation/tabs.ts";
import { backendHas, setCapabilities } from "../src/server/scope.ts";

const matches = (s: string, re: RegExp) => assert.ok(re.test(s), s);

const F = "/api/orgs/b/integrations/facebook";
const CRED = "/api/orgs/b/integrations/credentials";

test("設定與狀態:憑證狀態、canEdit 與 canPublish(組織管理員);憑證設好才算 configured;讀不到設定不丟錯", async () => {
  make("b", { [F + "/settings"]: { apiVersion: "", effectiveVersion: "v24.0", pages: [{ id: "1", name: "A" }], saved: true }, [CRED]: [{ kind: "facebook", configured: true, account: "2 pages", method: "page_tokens" }] });
  const v = await facebookView();
  assert.deepEqual([v.orgId, v.settings, v.credential.account, v.canEdit, v.canPublish, v.configured, v.error], ["b", { apiVersion: "", effectiveVersion: "v24.0", pages: [{ id: "1", name: "A" }] }, "2 pages", true, true, true, null]);
  // 成員:不能改、不能發佈;沒有憑證不算設好
  make("a", { "/api/orgs/a/integrations/credentials": [{ kind: "github", configured: true }] });
  const m = await facebookView();
  assert.deepEqual([m.canEdit, m.canPublish, m.configured, m.credential], [false, false, false, { kind: "facebook", configured: false }]);
  // 設定讀失敗:error 放進結果,其他欄位仍有預設
  make("b", { [F + "/settings"]: new Error("boom") });
  const e = await facebookView();
  assert.deepEqual([e.settings, e.configured, /boom/.test(e.error!)], [{ apiVersion: "", effectiveVersion: "", pages: [] }, false, true]);
});

test("讀取:專頁、貼文、成效、排程、草稿的參數轉成 query(refresh 與 insights=false 也是);都不是寫入", async () => {
  const a = make("b", {
    [F + "/pages"]: { pages: [] }, [F + "/pages?refresh=1"]: { pages: ["r"] }, [F + "/posts?page=1&limit=20"]: { pages: ["p"] }, [F + "/posts?page=1&insights=0&refresh=1"]: { pages: ["q"] },
    [F + "/insights?page=1&period=week&days=7"]: { pages: ["i"] }, [F + "/scheduled?page=1"]: { pages: ["s"] },
    [F + "/drafts?state=all&limit=100"]: { drafts: [], total: 0 },
  });
  assert.deepEqual(await fbPages(), { pages: [] } as any);
  assert.deepEqual(await fbPages({ refresh: true }), { pages: ["r"] } as any);
  assert.deepEqual(await fbPosts({ page: "1", limit: 20, junk: 1 } as any), { pages: ["p"] } as any);
  assert.deepEqual(await fbPosts({ page: "1", insights: false, refresh: true }), { pages: ["q"] } as any);
  assert.deepEqual(await fbInsights({ page: "1", period: "week", days: 7, token: "LEAK" } as any), { pages: ["i"] } as any);
  assert.deepEqual(await fbScheduled({ page: "1" }), { pages: ["s"] } as any);
  assert.deepEqual(await fbDrafts({ state: "all", limit: 100 }), { drafts: [], total: 0 });
  assert.ok(a.calls.every((c) => !c.includes("LEAK") && !c.includes("junk")));
  assert.ok(a.calls.every((c) => c.startsWith("GET")), "讀取不能送 POST");
  assert.equal(a.writes(), 0);
});

test("寫入:草稿與設定只送認得的欄位", async () => {
  const a = make("b");
  await saveDraft({ id: "d1", pageId: "1", message: "hi", link: "https://x.example", imageAttachment: "abc.png", proposedTime: "2026-12-01T02:00:00Z", source: "doc:1", token: "LEAK", confirm: true } as any);
  await deleteDraft("d 1");
  await saveFacebookSettings({ apiVersion: "v25.0", pages: [{ id: "1", name: "A" }], junk: 1 } as any);
  assert.equal(a.writes(), 3);
  assert.deepEqual(a.posts(), [
    `POST ${F}/drafts {"id":"d1","pageId":"1","message":"hi","link":"https://x.example","imageAttachment":"abc.png","proposedTime":"2026-12-01T02:00:00Z","source":"doc:1"}`,
    `POST ${F}/drafts/d%201/delete {}`,
    `POST ${F}/settings {"apiVersion":"v25.0","pages":[{"id":"1","name":"A"}]}`,
  ]);
});

test("發佈與取消排程:只有畫面明確傳 confirm: true 才送 true(其他送 false,由核心拒絕);when、page 才送;其他欄位丟掉", async () => {
  const a = make("b");
  await publishDraft("d1", { confirm: true });
  await publishDraft("d1", { confirm: true, when: "2026-12-01T02:00:00Z", message: "sneak", token: "LEAK" } as any);
  await publishDraft("d1", {} as any);
  await publishDraft("d1", { confirm: "true" } as any);
  await cancelScheduled("1_2", { page: "1", confirm: true });
  await cancelScheduled("1_2", { page: "1" } as any);
  assert.equal(a.writes(), 6);
  assert.deepEqual(a.posts(), [
    `POST ${F}/drafts/d1/publish {"confirm":true}`,
    `POST ${F}/drafts/d1/publish {"confirm":true,"when":"2026-12-01T02:00:00Z"}`,
    `POST ${F}/drafts/d1/publish {"confirm":false}`,
    `POST ${F}/drafts/d1/publish {"confirm":false}`,
    `POST ${F}/scheduled/1_2/cancel {"confirm":true,"page":"1"}`,
    `POST ${F}/scheduled/1_2/cancel {"confirm":false,"page":"1"}`,
  ]);
});

test("憑證:通用的寫入對 facebook 送 page_tokens 與貼上的 JSON(serviceAccountJson 欄位);標籤與輸入說明來自 plugin;只回狀態", async () => {
  setPlugins([facebook]);
  const json = '{"pages":[{"id":"1","token":"t"}]}';
  const a = make("b", { [CRED + "/facebook"]: { kind: "facebook", method: "page_tokens", configured: true, account: "1 page", hint: "1 page", token: "LEAK" } });
  const r = await setCredential("facebook", { serviceAccountJson: `  ${json}\n`, token: "ignored" });
  assert.deepEqual([a.writes(), r], [1, { kind: "facebook", method: "page_tokens", configured: true, account: "1 page", hint: "1 page" }]);
  assert.ok(a.calls.includes(`POST ${CRED}/facebook ${JSON.stringify({ method: "page_tokens", serviceAccountJson: json })}`));
  assert.ok(!JSON.stringify(r).includes("LEAK"));
  assert.deepEqual(credentialBody("facebook", { serviceAccountJson: json }), { method: "page_tokens", serviceAccountJson: json });
  assert.deepEqual([credentialField("facebook"), credentialLabel("facebook"), credentialInputLabel("facebook")], ["serviceAccountJson", "Facebook 粉絲專頁", "各專頁的 Page access token(JSON)"]);
  assert.equal(pluginCredentialKind("facebook")?.method, "page_tokens");
  // 輸入框提示是專頁權杖的 JSON 形狀,不是 GCP 的服務帳戶金鑰
  matches(credentialPlaceholder("facebook"), /^貼上 \{"pages".*內容不會顯示/);
  matches(credentialPlaceholder("gcp"), /服務帳戶金鑰/);
  setPlugins([]);
});

test("Meta 登入:只有管理員帶狀態;開始與完成轉成 POST,只有完成算寫入;Meta 應用程式憑證走通用的憑證卡片", async () => {
  setPlugins([facebook]);
  const status = { available: true, redirectUri: "https://o.example/cb", pending: true };
  const admin = make("b", { [F + "/connect"]: status, [CRED]: [{ kind: "facebook_app", configured: true, account: "app 1" }] });
  const v = await facebookView();
  assert.deepEqual([v.login, v.appCredential.account, v.configured], [status, "app 1", false]);
  const member = make("a");
  assert.equal((await facebookView()).login, null);
  assert.ok(!member.calls.some((c) => c.includes("/connect")), "成員不讀登入狀態");

  const a = make("b");
  await startFacebookConnect();
  assert.equal(a.writes(), 0);
  await finishFacebookConnect();
  assert.equal(a.writes(), 1);
  assert.deepEqual(a.posts(), [`POST ${F}/connect {}`, `POST ${F}/connect/finish {}`]);
  assert.deepEqual(credentialBody("facebook_app", { serviceAccountJson: ' {"appId":"1","appSecret":"s"} ' }), { method: "app_secret", serviceAccountJson: '{"appId":"1","appSecret":"s"}' });

  assert.deepEqual([connectErrorText("ok"), connectErrorText(undefined), connectErrorText("<b>x</b>")], [undefined, undefined, undefined]);
  matches(connectErrorText("denied") ?? "", /取消/);
  matches(connectErrorText("expired") ?? "", /失效/);
  const dialog = "https://www.facebook.com/v24.0/dialog/oauth?client_id=1";
  assert.equal(metaDialogUrl(dialog), dialog);
  for (const bad of ["https://evil.example/v24.0/dialog/oauth?x", "http://www.facebook.com/v24.0/dialog/oauth?x", "javascript:alert(1)"]) assert.throws(() => metaDialogUrl(bad));
  setPlugins([]);
});

test("plugin 移除:分頁與憑證種類都沒有(不認得的種類 400),AI 自動化頁只剩內建分頁", async () => {
  setPlugins([]);
  assert.deepEqual(pluginTabs("automation"), []);
  assert.deepEqual(automationTabs().map((t) => t.id), BUILTIN_TABS.map((t) => t.id));
  assert.deepEqual(automationTabs().map((t) => t.id), ["agents", "dispatch", "help", "log", "chain"]);
  assert.ok(!isPluginTab("facebook"));
  const a = make("b");
  assert.equal(await statusOf(setCredential("facebook", { serviceAccountJson: "{}" })), 400);
  assert.equal(pluginCredentialKind("facebook"), undefined);
  assert.equal(credentialLabel("facebook"), "facebook");
  assert.equal(a.calls.length, 0, "不該送出任何請求");
});

test("plugin 在:AI 自動化頁多一個分頁 facebook(排在內建之後,有圖示與功能 key);後端模組沒掛上或能力清單沒有就不算", () => {
  setPlugins([facebook]);
  assert.deepEqual(pluginTabs("automation").map(tabId), ["facebook"]);
  assert.deepEqual(automationTabs().map((t) => t.id), [...BUILTIN_TABS.map((t) => t.id), "facebook"]);
  assert.deepEqual(automationTabs().at(-1), { id: "facebook", label: "粉絲專頁" });
  assert.ok(isPluginTab("facebook") && !isPluginTab("agents") && !isPluginTab("nope"));
  assert.deepEqual(pluginTabs("automation")[0].key, "automation.facebook");
  assert.deepEqual(pluginTabs("monitoring"), []);
  // 功能開關:需要處理、執行日誌跟派發;plugin 的分頁用自己的 key
  assert.deepEqual(["help", "log", "inbox", "facebook"].map(automationFeatureKey), ["automation.dispatch", "automation.dispatch", "automation.inbox", "automation.facebook"]);
  assert.ok(pluginMounted("automation.facebook", (id) => id === "facebook"));
  assert.ok(!pluginMounted("automation.facebook", (id) => id === "integrations"));
  // server:能力清單有 automation 區段與 facebook 分頁才有;其他分頁照舊
  setCapabilities({ sections: ["automation"], devTabs: [], tabs: { automation: ["agents", "dispatch", "help", "chain", "facebook"] } });
  assert.ok(backendHas("automation.facebook") && backendHas("automation.agents") && !backendHas("automation.inbox"));
  setCapabilities({ sections: ["automation"], devTabs: [], tabs: { automation: ["agents", "dispatch", "help", "chain"] } });
  assert.ok(!backendHas("automation.facebook"));
  setCapabilities(undefined);
  setPlugins([]);
});

test("排程規則(同後端):10 分鐘到 75 天之後;datetime-local 與 ISO 互轉", () => {
  const now = Date.parse("2026-11-30T00:00:00Z");
  const at = (ms: number) => new Date(now + ms).toISOString();
  matches(scheduleProblem("", now) ?? "", /選排程/);
  matches(scheduleProblem("明天", now) ?? "", /選排程/);
  matches(scheduleProblem(at(MIN_LEAD_MS - 1000), now) ?? "", /10 分鐘/);
  matches(scheduleProblem(at(-3600_000), now) ?? "", /10 分鐘/);
  matches(scheduleProblem(at(MAX_LEAD_MS + 1000), now) ?? "", /75 天/);
  assert.equal(scheduleProblem(at(MIN_LEAD_MS + 1000), now), undefined);
  assert.equal(scheduleProblem(at(MAX_LEAD_MS - 1000), now), undefined);
  assert.equal(localInputToIso(""), "");
  assert.equal(localInputToIso("nope"), "");
  const iso = localInputToIso("2026-12-01T10:30");
  matches(iso, /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:00Z$/);
  assert.equal(isoToLocalInput(iso), "2026-12-01T10:30");
  assert.equal(isoToLocalInput(null), "");
});

test("畫面用的純函式:新舊提醒、指標值、草稿標題、附件 id", () => {
  assert.equal(freshNotice(undefined), undefined);
  assert.equal(freshNotice({ stale: false, rateLimited: false }), undefined);
  matches(freshNotice({ stale: true, rateLimited: true }) ?? "", /限流/);
  matches(freshNotice({ stale: true, staleReason: "Facebook returned an error" }) ?? "", /舊資料.*Facebook returned an error/);
  assert.equal(metricValue({ status: "ok", total: 1234.4 }), "1,234");
  assert.equal(metricValue({ status: "deprecated", total: null }), "—");
  assert.equal(metricValue({ status: "ok", total: null }), "—");
  assert.deepEqual([metricStatusLabel({ status: "deprecated" }), metricStatusLabel({ status: "unavailable" }), metricStatusLabel({ status: "ok" })], ["已淘汰", "無資料", undefined]);
  assert.equal(draftTitle({ message: "\n\n第一行\n第二行", link: "", imageAttachment: "" }), "第一行");
  assert.equal(draftTitle({ message: "x".repeat(50), link: "", imageAttachment: "" }), "x".repeat(40) + "…");
  assert.equal(draftTitle({ message: "", link: "https://x.example", imageAttachment: "" }), "https://x.example");
  assert.equal(draftTitle({ message: "", link: "", imageAttachment: "a.png" }), "(圖片)");
  assert.equal(draftTitle({ message: " ", link: "", imageAttachment: "" }), "(空白草稿)");
  assert.equal(attachmentId("/api/attachments/abc.png"), "abc.png");
  assert.equal(attachmentId("abc.png"), "abc.png");
});

test("草稿版本:存檔與發佈帶 version;處理結果不明的發佈送 outcome 與 confirm", async () => {
  const a = make("b");
  await saveDraft({ id: "d1", version: 3, message: "hi" } as any);
  await publishDraft("d1", { version: 4, confirm: true });
  await resolveDraft("d1", { outcome: "retry", confirm: true, token: "LEAK" } as any);
  assert.equal(a.writes(), 3);
  assert.deepEqual(a.posts(), [
    `POST ${F}/drafts {"id":"d1","version":3,"message":"hi"}`,
    `POST ${F}/drafts/d1/publish {"confirm":true,"version":4}`,
    `POST ${F}/drafts/d1/resolve {"confirm":true,"outcome":"retry"}`,
  ]);
});

test("編輯中的草稿被別處改了:沒改過的跟上最新版本;改過的保留打的字並回報衝突", () => {
  const server = (version: number, message: string, over: object = {}) => ({
    id: "d1", version, pageId: "1", pageName: "A", message, link: "", imageAttachment: "", imageUrl: "", source: "", state: "draft" as const,
    scheduledAt: null, graphPostId: "", error: "", createdBy: "a", createdAt: "", updatedAt: "", publishedBy: "", publishedAt: null, ...over,
  });
  const clean = loaded(fromDraft(server(1, "old")));
  const dirty = { ...clean, edit: { ...clean.edit, message: "my typing" } };
  assert.equal(syncDraft(clean, server(1, "old"), true).kind, "keep");
  assert.equal(syncDraft(dirty, server(1, "old"), true).kind, "keep");
  const adopted = syncDraft(clean, server(2, "theirs"), true);
  assert.deepEqual(adopted.kind === "adopt" && [adopted.state.edit.message, adopted.state.edit.version], ["theirs", 2]);
  assert.equal(syncDraft(dirty, server(2, "theirs"), true).kind, "conflict");
  // 只有狀態變了(例如發佈失敗):打的字留著,換到新版本
  const rebased = syncDraft(dirty, server(3, "old", { error: "x" }), true);
  assert.deepEqual(rebased.kind === "adopt" && [rebased.state.edit.message, rebased.state.edit.version, rebased.state.base.message], ["my typing", 3, "old"]);
  // 剛存完、清單還是舊的:不能倒退
  assert.equal(syncDraft(loaded(fromDraft(server(5, "new"))), server(4, "older"), true).kind, "keep");
  assert.equal(syncDraft(dirty, undefined, true).kind, "deleted");
  assert.equal(syncDraft(dirty, undefined, false).kind, "keep");
});

test("人工確認:排程還沒到時間的不能說成已發佈;沒有貼文編號的排程要能收回草稿", () => {
  const now = Date.parse("2026-12-01T00:00:00Z");
  const later = "2026-12-02T00:00:00Z", earlier = "2026-11-30T00:00:00Z";
  const pending = { state: "unconfirmed" as const, graphPostId: "" };
  const scheduled = resolveDialog({ ...pending, publishAt: later }, "published", now);
  assert.deepEqual([scheduled.title, scheduled.button], ["標記為已排程?", "標記為已排程"]);
  matches(scheduled.message, /不是已發佈/);
  for (const publishAt of [null, earlier]) assert.equal(resolveDialog({ ...pending, publishAt }, "published", now).title, "標記為已發佈?");
  assert.equal(resolveDialog({ ...pending, publishAt: later }, "retry", now).title, "允許重新發佈?");

  assert.ok(unlinkedSchedule({ state: "scheduled", graphPostId: "" }));
  assert.ok(!unlinkedSchedule({ state: "scheduled", graphPostId: "1_2" }));
  assert.ok(!unlinkedSchedule(pending));
  matches(resolveDialog({ state: "scheduled", graphPostId: "" }, "retry", now).message, /不會取消 Facebook 上的排程/);
  assert.deepEqual([scheduleDue({ scheduledAt: later }, now), scheduleDue({ scheduledAt: earlier }, now)], [false, true]);
});

// plugin voice(src/modules/voice):api.ts → 核心 REST、發佈一定要帶 confirm、憑證種類(通用憑證卡片的 method 與標籤)、
// 純函式(試聽網址、diff、確認框說明)、plugin 移除時分頁與憑證種類都消失(CI/CD 頁其他分頁照舊)
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf } from "./serverHarness.ts";
import voice from "../src/modules/voice/index.ts";
import { canCancel, canDiscard, canPublish, canRetry, diffLines, isActive, jobTitle, playableAudio, publishMessage, shortPath } from "../src/modules/voice/model.ts";
import { pluginCredentialKind, pluginMounted, pluginTabs, setPlugins, tabId } from "../src/modules/registry.ts";
import { cancelVoiceJob, discardVoiceJob, publishVoiceJob, retryVoiceJob, saveVoiceSettings, submitVoiceJob, voiceJob, voiceJobs, voiceView } from "../src/modules/voice/api.ts";
import { credentialBody, credentialInputLabel, credentialLabel, setCredential } from "../src/server/credentials.ts";
import { pipelinesTabs } from "../src/sections/pipelines/tabs.ts";
import { backendHas, setCapabilities } from "../src/server/scope.ts";

const V = "/api/orgs/b/integrations/voice";
const CRED = "/api/orgs/b/integrations/credentials";
const ID = "5b1c1f0e-0000-4000-8000-000000000001";

test("設定與狀態:isProduction 預設 true、憑證狀態、canEdit;憑證設好且有網址才算 configured;讀不到設定不丟錯", async () => {
  make("b", { [V + "/settings"]: { baseUrl: "https://site.example.com", bucket: "shuttle-voice", isProduction: false, saved: true }, [CRED]: [{ kind: "voice", configured: true, account: "site.example.com", method: "bearer" }] });
  const v = await voiceView();
  assert.deepEqual([v.settings, v.credential.account, v.canEdit, v.configured, v.error], [{ baseUrl: "https://site.example.com", bucket: "shuttle-voice", isProduction: false }, "site.example.com", true, true, null]);
  make("a", { "/api/orgs/a/integrations/voice/settings": { baseUrl: "https://site.example.com" }, "/api/orgs/a/integrations/credentials": [{ kind: "github", configured: true }] });
  const n = await voiceView();
  assert.deepEqual([n.configured, n.canEdit, n.credential, n.settings.isProduction], [false, false, { kind: "voice", configured: false }, true]);
  make("b", { [V + "/settings"]: new Error("boom") });
  const e = await voiceView();
  assert.deepEqual([e.settings, e.configured, /boom/.test(e.error!)], [{ baseUrl: "", bucket: "", isProduction: true }, false, true]);
});

test("工作清單:原樣(不是陣列就是空清單);讀不到丟錯讓畫面顯示原因", async () => {
  const jobs = [{ id: ID, state: "review", files: [] }];
  make("b", { [V + "/jobs"]: jobs });
  assert.deepEqual(await voiceJobs(), jobs as any);
  make("b", { [V + "/jobs"]: { not: "a list" } });
  assert.deepEqual(await voiceJobs(), []);
  make("b", { [V + "/jobs"]: Object.assign(new Error("denied"), { status: 403 }) });
  assert.equal(await statusOf(voiceJobs()), 403);
});

test("詳情是讀取;設定、送出、取消、重試、移除是寫入、只送認得的欄位", async () => {
  const a = make("b", { [V + `/jobs/${ID}`]: { id: ID, files: [] } });
  assert.deepEqual(await voiceJob(ID), { id: ID, files: [] } as any);
  assert.ok(a.calls.includes(`GET ${V}/jobs/${ID}`));
  assert.equal(a.writes(), 0);

  const w = make("b");
  await saveVoiceSettings({ baseUrl: "https://s.example.com", bucket: "b1", isProduction: false, token: "LEAK", junk: 1 } as any);
  await submitVoiceJob({ kind: "collect", script: "web/src/content/live/a.voice.json", options: { limit: 3 }, token: "LEAK" } as any);
  await cancelVoiceJob(ID);
  await retryVoiceJob(ID);
  await discardVoiceJob(ID);
  assert.equal(w.writes(), 5);
  assert.deepEqual(w.posts(), [
    `POST ${V}/settings {"baseUrl":"https://s.example.com","bucket":"b1","isProduction":false}`,
    `POST ${V}/jobs {"kind":"collect","script":"web/src/content/live/a.voice.json","options":{"limit":3}}`,
    `POST ${V}/jobs/${ID}/cancel {}`,
    `POST ${V}/jobs/${ID}/retry {}`,
    `POST ${V}/jobs/${ID}/discard {}`,
  ]);
  assert.ok(!w.calls.join("\n").includes("LEAK"));
});

test("發佈:畫面的確認框帶 true 才送 true,其他一律 false(核心回 400);id 進網址前編碼;沒有任何 agent 路由", async () => {
  const a = make("b");
  const sent = async (id: string, confirm: unknown) => {
    a.calls.length = 0;
    await publishVoiceJob(id, confirm as boolean);
    return a.posts();
  };
  assert.deepEqual(await sent(ID, true), [`POST ${V}/jobs/${ID}/publish {"confirm":true}`]);
  for (const confirm of [undefined, false, "true", 1]) assert.deepEqual(await sent(ID, confirm), [`POST ${V}/jobs/${ID}/publish {"confirm":false}`], String(confirm));
  assert.deepEqual(await sent("a/b?x", true), [`POST ${V}/jobs/a%2Fb%3Fx/publish {"confirm":true}`]);
  assert.equal(a.writes(), 6);
  // 畫面碰不到代理路由:送出的路徑都不含 /agent/
  assert.ok(!a.calls.some((c) => c.includes("/agent/")));
});

test("憑證:通用的寫入對 voice 送 bearer 與 token;標籤與輸入說明來自 plugin;只回狀態", async () => {
  setPlugins([voice]);
  const a = make("b", { [CRED + "/voice"]: { kind: "voice", method: "bearer", configured: true, account: "site.example.com", token: "LEAK" } });
  const r = await setCredential("voice", { token: "  adm_x  ", serviceAccountJson: "ignored" });
  assert.deepEqual([a.writes(), r], [1, { kind: "voice", method: "bearer", configured: true, account: "site.example.com" }]);
  assert.ok(a.calls.includes(`POST ${CRED}/voice {"method":"bearer","token":"adm_x"}`));
  assert.ok(!JSON.stringify(r).includes("LEAK"));
  assert.deepEqual(credentialBody("voice", { token: "t" }), { method: "bearer", token: "t" });
  assert.deepEqual([credentialLabel("voice"), credentialLabel("github"), credentialInputLabel("voice")], ["旁白發佈", "GitHub", "網站後台的管理員 API token(Bearer,只用來發佈)"]);
  assert.equal(pluginCredentialKind("voice")?.method, "bearer");
  setPlugins([]);
});

test("plugin 移除:分頁、憑證種類都沒有(憑證種類 400),CI/CD 頁沒有分頁", async () => {
  setPlugins([]);
  assert.deepEqual(pluginTabs("pipelines"), []);
  assert.deepEqual(pipelinesTabs(), []);
  const a = make("b");
  assert.equal(await statusOf(setCredential("voice", { token: "t" })), 400);
  assert.equal(pluginCredentialKind("voice"), undefined);
  assert.equal(credentialLabel("voice"), "voice");
  assert.equal(a.calls.length, 0, "不該送出任何請求");
});

test("plugin 在:CI/CD 頁多一個分頁 voice(有圖示);後端模組沒掛上或能力清單沒有就不算", () => {
  setPlugins([voice]);
  assert.deepEqual(pluginTabs("pipelines").map(tabId), ["voice"]);
  assert.deepEqual(pipelinesTabs().map((t) => t.value), ["voice"]);
  assert.deepEqual(pipelinesTabs().at(-1), { value: "voice", label: "旁白發佈" });
  assert.deepEqual(pluginTabs("monitoring"), []);
  assert.equal(pluginTabs("pipelines")[0].icon, "waveform");
  assert.ok(pluginMounted("pipelines.voice", (id) => id === "voice"));
  assert.ok(!pluginMounted("pipelines.voice", (id) => id === "integrations"));
  setCapabilities({ sections: ["pipelines"], devTabs: [], tabs: { pipelines: ["voice"] } });
  assert.ok(backendHas("pipelines.voice") && !backendHas("pipelines.runs"));
  setCapabilities({ sections: ["monitoring"], devTabs: [], tabs: {} });
  assert.ok(!backendHas("pipelines.voice"));
  setCapabilities(undefined);
  setPlugins([]);
});

test("純函式:試聽只播 storage.googleapis.com 的 https 網址;狀態判斷;diff 分行;確認框說明", () => {
  for (const [u, want] of [
    ["https://storage.googleapis.com/shuttle-voice/launch/a.mp3", true], ["http://storage.googleapis.com/b/o.mp3", false],
    ["https://storage.googleapis.com.evil.com/b/o.mp3", false], ["https://evil.com/storage.googleapis.com/b/o.mp3", false],
    ["https://user@storage.googleapis.com/b/o.mp3", false], ["https://storage.googleapis.com:8443/b/o.mp3", false], ["javascript:alert(1)", false], ["", false],
  ] as const) assert.equal(playableAudio(u), want, u);
  assert.deepEqual(["queued", "running", "review", "published"].map(isActive), [true, true, false, false]);
  assert.deepEqual(["queued", "running", "review", "published", "cancelled", "failed"].map(canCancel), [true, true, true, false, false, false]);
  assert.deepEqual(["review", "published", "queued"].map(canPublish), [true, false, false]);
  assert.deepEqual(["queued", "running", "review", "published", "cancelled", "failed"].map(canDiscard), [false, false, false, true, true, true]);
  assert.deepEqual([canRetry({ state: "failed" }), canRetry({ state: "cancelled" }), canRetry({ state: "failed", options: { importedFrom: "omixor-console" } })], [true, false, false]);
  assert.deepEqual([jobTitle({ kind: "batch", script: "" }), jobTitle({ kind: "collect", script: "" })], ["送出批次 · 全部腳本", "收結果"]);
  assert.equal(shortPath("web/src/content/live/launch/2.1.voice.json"), "launch/2.1.voice.json");
  assert.equal(jobTitle({ kind: "collect", script: "web/src/content/live/a.voice.json" }), "收結果 · a.voice.json");
  assert.deepEqual(diffLines("@@ -1,2 +1,2 @@\n a\n-b\n+c\n"), [{ kind: "hunk", text: "@@ -1,2 +1,2 @@" }, { kind: "ctx", text: " a" }, { kind: "del", text: "-b" }, { kind: "add", text: "+c" }]);
  assert.deepEqual(diffLines(""), []);
  const files = [{ path: "web/src/content/live/a.voice.json", sha256: "x", size: 1, publish: "ok" }, { path: "web/src/content/live/b.voice.json", sha256: "y", size: 1 }];
  assert.equal(publishMessage(files, true, "site.example.com"), "這會直接改正式站(site.example.com)的課程資料,學員立刻聽到新的旁白。\n• b.voice.json");
  assert.equal(publishMessage(files, false, "stage.example.com"), "會寫進 stage.example.com。\n• b.voice.json");
});

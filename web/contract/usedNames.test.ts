// 畫面用到的每個 view / action / tool 名稱,adapter(含 plugin)都要有實作;沒有的在這裡失敗。
// 掃 src/(不含 samples/、server/)的原始碼。經包裝函式傳名稱的寫法列在 CALL;用變數傳名稱的呼叫要列在 DYNAMIC,新的寫法才不會漏掃。
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { make } from "./serverHarness.ts";
import { setPlugins, type WebPlugin } from "../src/modules/registry.ts";

const root = new URL("../../", import.meta.url);
const src = new URL("../src/", import.meta.url);
const read = (f: string) => readFileSync(new URL(f, src), "utf8").replace(/^\s*(\/\/|\*|\/\*).*$/gm, "");

/** 沒有後端、畫面也不會出現的設定頁(下面另外確認伺服器的能力清單沒有宣告它) */
const HIDDEN: Record<string, string> = { "sections/settings/SettingsConnections.tsx": "connections", "sections/settings/SettingsAI.tsx": "ai" };
/** 用變數傳名稱的檔案(名稱在同檔或呼叫端以字面值寫出,由 CALL 掃到) */
const DYNAMIC = new Set(["api.ts", "lib/hooks.ts", "modules/facebook/FacebookTab.tsx", "modules/voice/VoiceTab.tsx", "sections/settings/OrgCredentialForm.tsx", "sections/settings/useConnectFlow.ts"]);

const GENERIC = String.raw`(?:<(?:[^<>()]|<[^<>]*>|\([^()]*\))*>)?`;
const CALL: [RegExp, "view" | "post"][] = [
  [new RegExp(String.raw`\b(?:useView|useList)${GENERIC}\(\s*"([a-z0-9_]+)"`, "g"), "view"],
  [new RegExp(String.raw`\b(?:useActionQuery|action|tool|useFb|act)${GENERIC}\(\s*"([a-z0-9_]+)"`, "g"), "post"],
  [/\brun\(\s*"([a-z]+_[a-z0-9_]+)"/g, "post"],
  [/\b(?:start|finish):\s*"([a-z]+_[a-z0-9_]+)"/g, "post"],
];
const VARIABLE = new RegExp(String.raw`\b(?:useView|useList|useActionQuery|action|tool)${GENERIC}\(\s*(?:name|start|finish)\b`);

const files = readdirSync(src, { recursive: true }).filter((f) => /\.tsx?$/.test(f) && !/^(samples|server)\//.test(f));

function usedNames() {
  const used = new Map<string, { kind: "view" | "post"; name: string; file: string }>();
  for (const file of files) {
    if (HIDDEN[file]) continue;
    const text = read(file);
    for (const [re, kind] of CALL) for (const m of text.matchAll(re)) used.set(`${kind}:${m[1]}`, { kind, name: m[1], file });
  }
  return [...used.values()];
}

async function allPlugins(): Promise<WebPlugin[]> {
  const ids = readdirSync(new URL("modules/", src), { recursive: true }).filter((f) => /^[^/]+\/index\.ts$/.test(f));
  return Promise.all(ids.map(async (f) => (await import(new URL("modules/" + f, src).href)).default));
}

test("畫面用到的 view / action / tool 都有實作", async () => {
  setPlugins(await allPlugins());
  const used = usedNames();
  assert.ok(used.length > 100, "掃到的名稱太少:" + used.length);
  const missing: string[] = [];
  for (const { kind, name, file } of used) {
    const { adapter } = make("b");
    // 假的回應內容可能讓轉換本身失敗,這裡只管「沒有提供這個功能」。cancel:issue_item_update 只支援取消
    const call = kind === "view" ? adapter.get("/api/view/" + name) : adapter.post("/api/action/" + name, { id: "x", issue: "x", kind: "github", cancel: true });
    await call.catch((e: any) => { if (String(e?.message).includes("沒有提供這個功能")) missing.push(`${kind} ${name}(${file})`); });
  }
  setPlugins([]);
  assert.deepEqual(missing, []);
});

// 伺服器的瀏覽器路由白名單(server 的 TestWebRoutesFile 產生):畫面打了不在裡面的路由會一律 403
test("畫面打的路由都在伺服器的瀏覽器白名單裡", async () => {
  setPlugins(await allPlugins());
  const patterns: string[] = JSON.parse(readFileSync(new URL("contract/webRoutes.json", new URL("../", import.meta.url)), "utf8"));
  const allowed = patterns.map((p) => new RegExp("^" + p.replace(/\{[^}]+\}/g, "[^/]*") + "$")); // 假參數沒給的 id 是空字串
  const sent = new Map<string, string>();
  for (const { kind, name } of usedNames()) {
    const { adapter, calls } = make("b");
    const call = kind === "view" ? adapter.get("/api/view/" + name) : adapter.post("/api/action/" + name, { id: "x", issue: "x", kind: "github", cancel: true });
    await call.catch(() => {});
    for (const c of calls) {
      const [method, url] = c.split(" ");
      sent.set(`${method} ${url.split("?")[0]}`, name);
    }
  }
  setPlugins([]);
  assert.ok(sent.has("GET /api/orgs/b/agent-tasks//preview"), "沒掃到開始前的預覽");
  // /api/version 不是需要登入權限的核心路由,不經過白名單;office 只編進本機發行組合,它的路由由模組自己的測試檢查(core/modules/office)
  const exempt = (r: string) => r === "GET /api/version" || r.startsWith("GET /api/orgs/b/office/");
  const denied = [...sent].filter(([r]) => !exempt(r) && !allowed.some((re) => re.test(r)));
  assert.deepEqual(denied, []);
});

test("用變數傳名稱的呼叫都有登記", () => {
  assert.deepEqual(files.filter((f) => !DYNAMIC.has(f) && !HIDDEN[f] && VARIABLE.test(read(f))), []);
});

test("沒掃的設定頁,伺服器的能力清單沒有宣告(宣告了就要實作)", () => {
  const modules = readdirSync(new URL("core/modules/", root), { recursive: true }).filter((f) => /\.go$/.test(f) && !f.endsWith("_test.go"));
  const go = [new URL("server/webroutes.go", root), ...modules.map((f) => new URL("core/modules/" + f, root))].map((u) => readFileSync(u, "utf8")).join("\n");
  const tabs = [...go.matchAll(/"settings":\s*\{([^}]*)\}/g)].map((m) => m[1]).join(",");
  assert.ok(tabs.includes('"members"'), "沒掃到能力清單");
  assert.deepEqual(Object.values(HIDDEN).filter((t) => tabs.includes(`"${t}"`)), []);
});

// 設定頁的分頁清單照能力清單過濾,上面的 HIDDEN 才成立
test("設定頁照後端能力清單決定顯示哪些分頁", () => {
  assert.ok(read("sections/settings/SettingsView.tsx").includes('backendHas("settings." + p.id)'));
});

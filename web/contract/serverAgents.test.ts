// 虛擬角色與任務(AI 自動化的角色、派發、需要處理)的資料層:路由與參數
import { test } from "node:test";
import assert from "node:assert/strict";
import * as agents from "../src/server/agents.ts";
import { canManageAgents } from "../src/models/domain.ts";
import { backendHas, setCapabilities } from "../src/server/scope.ts";
import { ApiError } from "../src/lib/http.ts";
import { badges } from "../src/server/badges.ts";
import { make, statusOf } from "./serverHarness.ts";

const A = "/api/orgs/b/agents";
const T = "/api/orgs/b/agent-tasks";

test("agentsOverview:角色加全部任務;管理員才 canEdit(成員只讀)", async () => {
  const reply = { [A]: [{ id: "bot", name: "小幫手" }], [T]: [{ id: "T-1", agentId: "bot", status: "queued" }] };
  make("b", reply);
  assert.deepEqual(await agents.agentsOverview() as any, { agents: [{ id: "bot", name: "小幫手" }], tasks: [{ id: "T-1", agentId: "bot", status: "queued" }], canEdit: true });
  make("a", { "/api/orgs/a/agents": [], "/api/orgs/a/agent-tasks": [] });
  assert.deepEqual(await agents.agentsOverview(), { agents: [], tasks: [], canEdit: false });
  assert.equal(canManageAgents({ canEdit: false }), false);
  assert.equal(canManageAgents({}), true); // console 沒有這個欄位
  assert.equal(canManageAgents(undefined), true);
});

test("角色:儲存只送角色欄位;刪除帶 transferTo、409 的 code 與 taskCounts 照丟;例行任務立刻排", async () => {
  const conflict = new ApiError("角色 bot 名下還有 2 筆任務", 409, { code: "agentHasTasks", taskCounts: { queued: 2 }, total: 2 });
  const a = make("b", { [A + "/bot/delete"]: conflict });
  await agents.saveAgent({ id: "bot", name: "n", role: "r", symbol: "s", color: "blue", instructions: "i", active: true, routines: [], docAccess: {}, createdAt: "t", actorId: "x" } as any);
  assert.equal(a.writes(), 1);
  assert.ok(a.calls.includes(`POST ${A} {"id":"bot","name":"n","role":"r","symbol":"s","color":"blue","instructions":"i","active":true,"routines":[],"docAccess":{}}`));
  const err: any = await agents.deleteAgent("bot").catch((e) => e);
  assert.deepEqual([err.status, err.data.code, err.data.taskCounts], [409, "agentHasTasks", { queued: 2 }]);
  assert.equal(a.writes(), 1);
  await agents.deleteAgent("helper", "bot");
  assert.ok(a.calls.includes(`POST ${A}/helper/delete {"transferTo":"bot"}`));
  await agents.runRoutine("bot", "r 1");
  assert.equal(a.writes(), 3);
  assert.ok(a.calls.includes(`POST ${A}/bot/routines/r%201/run {}`));
});

test("任務:派發、取消、退回、回覆、轉移走核心路由;都是寫入", async () => {
  const a = make("b", { [T]: { id: "T-9" } });
  await agents.createTask({ agentId: "bot", title: "t", instructions: "i", priority: "high", issue: "ISS-1", author: "x@y", links: ["z"] } as any);
  assert.equal(a.writes(), 1);
  assert.ok(a.calls.includes(`POST ${T} {"agentId":"bot","title":"t","instructions":"i","priority":"high","issue":"ISS-1"}`)); // 不送署名與 links
  for (const [run, url, body] of [
    [() => agents.cancelTask("T-1"), T + "/T-1/cancel", "{}"], [() => agents.requeueTask("T-1"), T + "/T-1/requeue", "{}"],
    [() => agents.replyTask("T-1", "好"), T + "/T-1/reply", '{"text":"好"}'],
    [() => agents.transferTasks({ from: "a", to: "b", scope: "all", extra: 1 } as any), T + "/transfer", '{"from":"a","to":"b","scope":"all"}'],
  ] as const) {
    const before = a.writes();
    await run();
    assert.equal(a.writes(), before + 1, url);
    assert.ok(a.calls.includes(`POST ${url} ${body}`), url);
  }
  // 成員派沒有組織鏈的角色:核心 403 照丟
  make("a", { "/api/orgs/a/agent-tasks": new ApiError("沒有組織鏈", 403) });
  assert.equal(await statusOf(agents.createTask({ agentId: "bot", title: "t" })), 403);
});

test("agentPrompt:只產生文字,不是寫入;找不到角色時用給的名稱", async () => {
  const a = make("b", { [A]: [{ id: "bot", name: "小幫手" }] });
  const all = await agents.agentPrompt("bot");
  assert.equal(a.writes(), 0);
  assert.equal(all, agents.promptText({ id: "bot", name: "小幫手" }));
  assert.ok(all.includes("「小幫手」(id: bot)") && all.includes("依序領取"));
  const one = await agents.agentPrompt("bot", "T-3");
  assert.ok(one.includes("任務 T-3") && !one.includes("依序領取"));
  assert.ok((await agents.agentPrompt("ghost")).includes("id: ghost"));
});

test("能力:AI 自動化有角色、派發、需要處理、執行日誌、組織鏈;流程、待核准沒有", () => {
  setCapabilities({ sections: ["automation"], devTabs: [], tabs: { automation: ["agents", "dispatch", "help", "log", "chain"] } });
  for (const t of ["agents", "dispatch", "help", "log", "chain"]) assert.ok(backendHas("automation." + t), t);
  for (const t of ["inbox", "flows", "runs", "insights", "runner"]) assert.ok(!backendHas("automation." + t), t);
  setCapabilities(undefined);
});

test("側邊欄徽章:需要協助(blocked)的角色任務數放在 automation(同 console);沒有就沒有這個鍵", async () => {
  make("b", { [T]: [{ id: "T-1", status: "blocked" }, { id: "T-2", status: "queued" }, { id: "T-3", status: "blocked" }] });
  assert.equal((await badges()).automation, 2);
  make("b", { [T]: [{ id: "T-1", status: "queued" }] });
  assert.equal("automation" in (await badges()), false);
});

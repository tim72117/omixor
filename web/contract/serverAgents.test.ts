// 虛擬角色與任務(AI 自動化的角色、派發、需要處理)的資料層:view、action、tool 的路由與參數
import { test } from "node:test";
import assert from "node:assert/strict";
import { agentPrompt } from "../src/server/agents.ts";
import { canManageAgents } from "../src/models/domain.ts";
import { backendHas, setCapabilities } from "../src/server/scope.ts";
import { ApiError } from "../src/lib/http.ts";
import { make, statusOf } from "./serverHarness.ts";

const A = "/api/orgs/b/agents";
const T = "/api/orgs/b/agent-tasks";

test("agents view:角色加全部任務;管理員才 canEdit(成員只讀)", async () => {
  const reply = { [A]: [{ id: "bot", name: "小幫手" }], [T]: [{ id: "T-1", agentId: "bot", status: "queued" }] };
  const admin = make("b", reply);
  assert.deepEqual(await admin.adapter.get("/api/view/agents"), { agents: [{ id: "bot", name: "小幫手" }], tasks: [{ id: "T-1", agentId: "bot", status: "queued" }], canEdit: true });
  const member = make("a", { "/api/orgs/a/agents": [], "/api/orgs/a/agent-tasks": [] });
  assert.deepEqual(await member.adapter.get("/api/view/agents"), { agents: [], tasks: [], canEdit: false });
  assert.equal(canManageAgents({ canEdit: false }), false);
  assert.equal(canManageAgents({}), true); // console 沒有這個欄位
  assert.equal(canManageAgents(undefined), true);
});

test("角色:儲存只送角色欄位;刪除帶 transferTo、409 的 code 與 taskCounts 照丟;例行任務立刻排", async () => {
  const conflict = new ApiError("角色 bot 名下還有 2 筆任務", 409, { code: "agentHasTasks", taskCounts: { queued: 2 }, total: 2 });
  const a = make("b", { [A + "/bot/delete"]: conflict });
  const r = await a.adapter.post("/api/action/agent_upsert", { id: "bot", name: "n", role: "r", symbol: "s", color: "blue", instructions: "i", active: true, routines: [], docAccess: {}, createdAt: "t", actorId: "x" });
  assert.equal(r.write, true);
  assert.ok(a.calls.includes(`POST ${A} {"id":"bot","name":"n","role":"r","symbol":"s","color":"blue","instructions":"i","active":true,"routines":[],"docAccess":{}}`));
  const err: any = await a.adapter.post("/api/action/agent_delete", { id: "bot" }).catch((e) => e);
  assert.deepEqual([err.status, err.data.code, err.data.taskCounts], [409, "agentHasTasks", { queued: 2 }]);
  await a.adapter.post("/api/action/agent_delete", { id: "helper", transferTo: "bot" }).catch(() => undefined);
  assert.ok(a.calls.includes(`POST ${A}/helper/delete {"transferTo":"bot"}`));
  assert.equal((await a.adapter.post("/api/action/agent_routine_run", { agent: "bot", routine: "r 1" })).write, true);
  assert.ok(a.calls.includes(`POST ${A}/bot/routines/r%201/run {}`));
});

test("任務:派發、取消、退回、回覆、轉移走核心路由;都是寫入", async () => {
  const a = make("b", { [T]: { id: "T-9" } });
  const made = await a.adapter.post("/api/tool/agent_task_create", { assign_to: "bot", title: "t", instructions: "i", priority: "high", issue: "ISS-1", author: "x@y", links: ["z"] });
  assert.equal(made.write, true);
  assert.ok(a.calls.includes(`POST ${T} {"agentId":"bot","title":"t","instructions":"i","priority":"high","issue":"ISS-1"}`)); // 不送署名與 links
  for (const [name, args, url, body] of [
    ["agent_task_cancel", { id: "T-1" }, T + "/T-1/cancel", "{}"], ["agent_task_requeue", { id: "T-1" }, T + "/T-1/requeue", "{}"],
    ["agent_task_reply", { id: "T-1", text: "好" }, T + "/T-1/reply", '{"text":"好"}'],
    ["agent_task_transfer", { from: "a", to: "b", scope: "all", extra: 1 }, T + "/transfer", '{"from":"a","to":"b","scope":"all"}'],
  ] as const) {
    assert.equal((await a.adapter.post("/api/action/" + name, args)).write, true, name);
    assert.ok(a.calls.includes(`POST ${url} ${body}`), name);
  }
  // 成員派沒有組織鏈的角色:核心 403 照丟
  const denied = make("a", { "/api/orgs/a/agent-tasks": new ApiError("沒有組織鏈", 403) });
  assert.equal(await statusOf(denied.adapter.post("/api/tool/agent_task_create", { assign_to: "bot", title: "t" })), 403);
});

test("agent_prompt:只產生文字,不是寫入;找不到角色時用給的名稱", async () => {
  const a = make("b", { [A]: [{ id: "bot", name: "小幫手" }] });
  const all = await a.adapter.post("/api/action/agent_prompt", { agent: "bot" });
  assert.equal(all.write, false);
  assert.equal((all.data as any).text, agentPrompt({ id: "bot", name: "小幫手" }));
  assert.ok((all.data as any).text.includes("「小幫手」(id: bot)") && (all.data as any).text.includes("依序領取"));
  const one = (await a.adapter.post("/api/action/agent_prompt", { agent: "bot", task: "T-3" })).data as any;
  assert.ok(one.text.includes("任務 T-3") && !one.text.includes("依序領取"));
  assert.ok(((await a.adapter.post("/api/action/agent_prompt", { agent: "ghost" })).data as any).text.includes("id: ghost"));
});

test("能力:AI 自動化有角色、派發、需要處理、執行日誌、組織鏈;流程、待核准沒有", () => {
  setCapabilities({ sections: ["automation"], devTabs: [], tabs: { automation: ["agents", "dispatch", "help", "log", "chain"] } });
  for (const t of ["agents", "dispatch", "help", "log", "chain"]) assert.ok(backendHas("automation." + t), t);
  for (const t of ["inbox", "flows", "runs", "insights", "runner"]) assert.ok(!backendHas("automation." + t), t);
  setCapabilities(undefined);
});

test("側邊欄徽章:需要協助(blocked)的角色任務數放在 automation(同 console);沒有就沒有這個鍵", async () => {
  const some = make("b", { [T]: [{ id: "T-1", status: "blocked" }, { id: "T-2", status: "queued" }, { id: "T-3", status: "blocked" }] });
  assert.equal(((await some.adapter.get("/api/view/badges")) as any).automation, 2);
  const none = make("b", { [T]: [{ id: "T-1", status: "queued" }] });
  assert.equal("automation" in ((await none.adapter.get("/api/view/badges")) as any), false);
});

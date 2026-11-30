// omixor-runner 的資料層:view runners、單筆日誌、遠端指令的路由與參數
import { test } from "node:test";
import assert from "node:assert/strict";
import { make } from "./serverHarness.ts";

const R = "/api/orgs/b/runners";

test("runners view 讀 runner 與紀錄;單筆日誌帶 runner 與 run;指令只送 action 與 taskId", async () => {
  const a = make("b", { [R]: [{ id: "r1" }], "/api/orgs/b/runner-runs": [{ runId: "T-1-1" }], [R + "/r1/runs/T-1-1"]: { runId: "T-1-1" } });
  assert.deepEqual(await a.adapter.get("/api/view/runners"), { runners: [{ id: "r1" }], runs: [{ runId: "T-1-1" }] });
  const log = await a.adapter.post("/api/action/runner_run", { runner: "r1", run: "T-1-1" });
  assert.equal(log.write, false);
  assert.deepEqual(log.data, { runId: "T-1-1" });
  const sent = await a.adapter.post("/api/action/runner_command", { runner: "r1", action: "start", taskId: "T-2", workdir: "/etc", allowBash: true });
  assert.equal(sent.write, true);
  assert.ok(a.calls.includes(`POST ${R}/r1/command {"action":"start","taskId":"T-2"}`));
});

test("角色設定:讀寫的路由;工作資料夾與 allowBash 送不出去", async () => {
  const a = make("b", { [R + "/r1/settings"]: { supported: true } });
  const read = await a.adapter.post("/api/action/runner_settings", { runner: "r1" });
  assert.equal(read.write, false);
  assert.deepEqual(read.data, { supported: true });
  const saved = await a.adapter.post("/api/action/runner_setting_save", {
    runner: "r1", agentId: "dev", autoRun: false, model: "opus", effort: "", timeoutMinutes: 10, baseRevision: "ab", workdir: "/", allowBash: true,
  });
  assert.equal(saved.write, true);
  assert.ok(a.calls.includes(`POST ${R}/r1/settings {"agentId":"dev","autoRun":false,"model":"opus","effort":"","timeoutMinutes":10,"baseRevision":"ab"}`), a.calls.join("\n"));
});

test("開始前的預覽讀那個任務;開始指令帶著確認過的版本", async () => {
  const a = make("b", { "/api/orgs/b/agent-tasks/T-2/preview": { digest: "abc" } });
  const v = await a.adapter.post("/api/action/runner_task_preview", { taskId: "T-2" });
  assert.equal(v.write, false);
  assert.deepEqual(v.data, { digest: "abc" });
  await a.adapter.post("/api/action/runner_command", { runner: "r1", action: "start", taskId: "T-2", digest: "abc" });
  assert.ok(a.calls.includes(`POST ${R}/r1/command {"action":"start","taskId":"T-2","digest":"abc"}`), a.calls.join("\n"));
});

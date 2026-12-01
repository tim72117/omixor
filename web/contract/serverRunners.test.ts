// omixor-runner 的資料層:狀態、單筆日誌、遠端指令的路由與參數
import { test } from "node:test";
import assert from "node:assert/strict";
import * as runners from "../src/server/runners.ts";
import { make } from "./serverHarness.ts";

const R = "/api/orgs/b/runners";

test("讀 runner 與紀錄;單筆日誌帶 runner 與 run;指令只送 action 與 taskId", async () => {
  const a = make("b", { [R]: [{ id: "r1" }], "/api/orgs/b/runner-runs": [{ runId: "T-1-1" }], [R + "/r1/runs/T-1-1"]: { runId: "T-1-1" } });
  assert.deepEqual(await runners.runnersOverview() as any, { runners: [{ id: "r1" }], runs: [{ runId: "T-1-1" }] });
  assert.deepEqual(await runners.runnerRun("r1", "T-1-1") as any, { runId: "T-1-1" });
  assert.equal(a.writes(), 0);
  await runners.sendRunnerCommand("r1", { action: "start", taskId: "T-2", workdir: "/etc", allowBash: true } as any);
  assert.equal(a.writes(), 1);
  assert.ok(a.calls.includes(`POST ${R}/r1/command {"action":"start","taskId":"T-2"}`));
});

test("角色設定:讀寫的路由;工作資料夾與 allowBash 送不出去", async () => {
  const a = make("b", { [R + "/r1/settings"]: { supported: true } });
  assert.deepEqual(await runners.runnerSettings("r1") as any, { supported: true });
  assert.equal(a.writes(), 0);
  await runners.saveRunnerSetting("r1", { agentId: "dev", autoRun: false, model: "opus", effort: "", timeoutMinutes: 10, baseRevision: "ab", workdir: "/", allowBash: true } as any);
  assert.equal(a.writes(), 1);
  assert.ok(a.calls.includes(`POST ${R}/r1/settings {"agentId":"dev","autoRun":false,"model":"opus","effort":"","timeoutMinutes":10,"baseRevision":"ab"}`), a.calls.join("\n"));
});

test("開始前的預覽讀那個任務;開始指令帶著確認過的版本", async () => {
  const a = make("b", { "/api/orgs/b/agent-tasks/T-2/preview": { digest: "abc" } });
  assert.deepEqual(await runners.taskPreview("T-2") as any, { digest: "abc" });
  assert.equal(a.writes(), 0);
  await runners.sendRunnerCommand("r1", { action: "start", taskId: "T-2", digest: "abc" });
  assert.ok(a.calls.includes(`POST ${R}/r1/command {"action":"start","taskId":"T-2","digest":"abc"}`), a.calls.join("\n"));
});

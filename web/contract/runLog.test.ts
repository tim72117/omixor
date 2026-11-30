// 執行日誌頁籤的純邏輯:依角色與結果篩選、紀錄裡的角色清單、結果的顯示、runner 能下的指令。
import { test } from "node:test";
import assert from "node:assert/strict";
import { filterRuns, heldStart, holdReason, isHeld, outcomeOf, runRoles, runnerActions, shownOutcome } from "../src/sections/automation/runLogModel.ts";

const mk = (taskId: string, agentId: string, outcome: string) => ({ taskId, agentId, agentName: `角色${agentId}`, outcome }) as any;
const history = [mk("T-4", "a", "error"), mk("T-3", "b", "done"), mk("T-2", "a", "done"), mk("T-1", "b", "blocked")];

test("篩選:角色與結果可以同時用,順序不變", () => {
  assert.deepEqual(filterRuns(history, "", "all").map((r: any) => r.taskId), ["T-4", "T-3", "T-2", "T-1"]);
  assert.deepEqual(filterRuns(history, "a", "all").map((r: any) => r.taskId), ["T-4", "T-2"]);
  assert.deepEqual(filterRuns(history, "", "done").map((r: any) => r.taskId), ["T-3", "T-2"]);
  assert.deepEqual(filterRuns(history, "b", "blocked").map((r: any) => r.taskId), ["T-1"]);
  assert.deepEqual(filterRuns(history, "a", "blocked"), []);
});

test("角色清單:同一個角色只列一次,依第一次出現的順序", () => {
  assert.deepEqual(runRoles(history), [{ id: "a", name: "角色a" }, { id: "b", name: "角色b" }]);
  assert.deepEqual(runRoles([]), []);
});

test("結果顯示:已知的有中文,未知的照原字串;執行中但 runner 沒在跑它 = 沒有回報結果", () => {
  assert.equal(outcomeOf("blocked").label, "需要協助");
  assert.equal(outcomeOf("weird").label, "weird");
  const run = { outcome: "running", runnerId: "r1", taskId: "T-1" };
  assert.equal(shownOutcome(run, [{ id: "r1", online: true, taskId: "T-1" }]).label, "執行中");
  assert.equal(shownOutcome(run, [{ id: "r1", online: false, taskId: "T-1" }]).label, "沒有回報結果");
});

test("指令按鈕:沒權限或離線沒有;沒允許遠端啟動時沒有恢復與啟動", () => {
  const r = { canControl: true, isOwner: true, online: true, paused: false, remoteControl: false } as any;
  assert.deepEqual(runnerActions({ ...r, canControl: false }), []);
  assert.deepEqual(runnerActions({ ...r, online: false }), []);
  assert.deepEqual(runnerActions(r), ["pause"]);
  assert.deepEqual(runnerActions({ ...r, paused: true, taskId: "T-1" }), ["stop"]);
  assert.deepEqual(runnerActions({ ...r, remoteControl: true }), ["pause", "start"]);
  assert.deepEqual(runnerActions({ ...r, remoteControl: true, paused: true }), ["resume", "start"]);
  assert.deepEqual(runnerActions({ ...r, remoteControl: true, pendingCommand: "start" }), ["pause"]);
  assert.deepEqual(runnerActions({ ...r, pendingCommand: "pause" }), []);
  // 組織管理員(不是擁有者):只有暫停、停止,恢復與啟動不給
  const admin = { ...r, isOwner: false, remoteControl: true };
  assert.deepEqual(runnerActions(admin), ["pause"]);
  assert.deepEqual(runnerActions({ ...admin, paused: true }), []);
  assert.deepEqual(runnerActions({ ...admin, paused: true, taskId: "T-1" }), ["stop"]);
});

test("等擁有者開始:原因的說明、誰能按開始", () => {
  assert.ok(holdReason("others").includes("其他人"));
  assert.equal(holdReason("weird"), "weird");
  assert.equal(isHeld([{ held: [{ taskId: "T-1", reason: "others" }] }, {}], "T-1"), true);
  assert.equal(isHeld([{}], "T-1"), false);
  const r = { canControl: true, isOwner: true, online: true, paused: false, remoteControl: true } as any;
  assert.deepEqual(heldStart(r, "T-1"), { button: true, hint: "" });
  assert.equal(heldStart({ ...r, isOwner: false }, "T-1").button, false);
  assert.ok(heldStart({ ...r, remoteControl: false }, "T-1").hint.includes("omixor-runner start T-1"));
  assert.ok(heldStart({ ...r, online: false }, "T-1").hint.includes("omixor-runner start T-1"));
  assert.equal(heldStart({ ...r, taskId: "T-9" }, "T-1").button, false);
  // 按了開始、runner 還沒取走:閒著等指令,不能說忙碌
  const waiting = heldStart({ ...r, pendingCommand: "start", pendingTaskId: "T-1" }, "T-1");
  // 開始的是別的任務:不能每一筆都說「已送出」
  assert.deepEqual(heldStart({ ...r, pendingCommand: "start", pendingTaskId: "T-1" }, "T-2"), { button: false, hint: "上一個指令還在等 runner 取走,之後才能開始" });
  assert.deepEqual(waiting, { button: false, hint: "已送出開始指令,等 runner 取走" });
  assert.ok(!heldStart({ ...r, pendingCommand: "pause" }, "T-1").hint.includes("忙碌"));
  assert.ok(heldStart({ ...r, taskId: "T-9" }, "T-1").hint.includes("忙碌"));
});

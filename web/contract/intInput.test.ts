// 整數輸入框與例行任務時間:打字中不代填,清得掉;沒填好不能存。
import { test } from "node:test";
import assert from "node:assert/strict";
import { parseIntIn, settleIntIn } from "../src/lib/intInput.ts";
import { nextRun, routineForSave, routineTimeReady, routineWithValidWeekday } from "../src/sections/automation/routineModel.ts";
import type { AgentRoutine } from "../src/models";

test("清空與打到一半不代填;超出範圍不算數;離開欄位才收進範圍", () => {
  assert.equal(parseIntIn("", 0, 23), undefined);
  assert.equal(parseIntIn("0", 0, 23), 0);
  assert.equal(parseIntIn("24", 0, 23), undefined);
  assert.equal(parseIntIn("1.5", 1, 48), undefined);
  assert.equal(parseIntIn("-1", 0, 23), undefined);
  assert.equal(settleIntIn("", 1, 48), "");
  assert.equal(settleIntIn("99", 1, 48), "48");
  assert.equal(settleIntIn("0", 1, 48), "1");
});

test("例行任務:只看這個種類用得到的欄位;沒用到的空欄位送出前換回預設", () => {
  const r = { kind: "daily", hour: 9, minute: 0, everyHours: NaN } as AgentRoutine;
  assert.equal(routineTimeReady(r), true);
  assert.equal(routineForSave(r).everyHours, 6);
  assert.equal(routineTimeReady({ ...r, minute: NaN }), false);
  assert.equal(routineTimeReady({ ...r, kind: "hourly" }), false);
});

test("下次執行時間:設定不正確回 undefined(不能卡在迴圈裡)", () => {
  // 2026-01-01 是週四;weekday 1 = 週日
  const r = { kind: "weekly", hour: 9, minute: 30, weekday: 2, everyHours: 6, createdAt: new Date(2026, 0, 1, 10, 0).toISOString() } as AgentRoutine;
  assert.deepEqual(nextRun(r), new Date(2026, 0, 5, 9, 30));
  assert.deepEqual(nextRun({ ...r, weekday: 5 }), new Date(2026, 0, 8, 9, 30));
  assert.deepEqual(nextRun({ ...r, kind: "daily" }), new Date(2026, 0, 2, 9, 30));
  assert.deepEqual(nextRun({ ...r, kind: "hourly" }), new Date(2026, 0, 1, 16, 0));
  for (const bad of [{ weekday: 2.5 }, { hour: NaN }, { minute: 60 }]) assert.equal(nextRun({ ...r, ...bad }), undefined);
  assert.equal(nextRun({ ...r, createdAt: "x" }), undefined);
});

test("每週的星期幾:和核心 WithValidTime 一樣,沒給(0)是星期一、超出範圍夾回 1–7,下次時間照夾過的算", () => {
  const r = { kind: "weekly", hour: 9, minute: 30, weekday: 2, everyHours: 6, createdAt: new Date(2026, 0, 1, 10, 0).toISOString() } as AgentRoutine;
  const wd = (weekday: number, kind: AgentRoutine["kind"] = "weekly") => routineWithValidWeekday({ ...r, kind, weekday }).weekday;
  assert.deepEqual([0, 1, 7, 8, -3, 4].map((n) => wd(n)), [2, 1, 7, 7, 1, 4]);
  assert.equal(wd(0, "daily"), 0); // 只有每週的才夾
  assert.deepEqual(nextRun({ ...r, weekday: 0 }), nextRun(r)); // 星期一
  assert.deepEqual(nextRun({ ...r, weekday: 8 }), new Date(2026, 0, 3, 9, 30)); // 週六
});

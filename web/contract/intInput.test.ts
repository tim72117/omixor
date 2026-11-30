// 整數輸入框與例行任務時間:打字中不代填,清得掉;沒填好不能存。
import { test } from "node:test";
import assert from "node:assert/strict";
import { parseIntIn, settleIntIn } from "../src/lib/intInput.ts";
import { routineForSave, routineTimeReady } from "../src/sections/automation/routineModel.ts";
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

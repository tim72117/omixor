// 事件:每週趨勢要含今天;指揮官選單沒有角色時不顯示空括號
import { test } from "node:test";
import assert from "node:assert/strict";
import { countIn, weekBuckets } from "../src/sections/incidents/incStatsModel.ts";
import { personLabel } from "../src/lib/personLabel.ts";

const at = (m: number, d: number, h = 12, min = 0) => new Date(2026, m - 1, d, h, min).getTime();
const inc = (ms: number, sev = 2) => ({ sev, startedAt: new Date(ms).toISOString() });

test("每週趨勢:最後一格含今天一整天,格子相連不重疊", () => {
  const now = at(12, 1, 15);
  const w = weekBuckets(now);
  assert.deepEqual(w.map((x) => x.label), ["11/3", "11/10", "11/17", "11/24", "12/1"]);
  for (let i = 1; i < w.length; i++) assert.equal(w[i].start, w[i - 1].end);
  assert.equal(w[4].start, at(11, 25, 0));
  assert.equal(w[4].end, at(12, 2, 0));
  const list = [inc(at(12, 1, 0)), inc(at(12, 1, 14)), inc(at(12, 1, 23, 59)), inc(at(11, 25, 0)), inc(at(11, 24, 23, 59)), inc(at(12, 1), 1)];
  assert.equal(countIn(list, 2, w[4], now), 4);
  assert.equal(countIn(list, 2, w[3], now), 1);
  assert.equal(countIn([{ sev: 2 }], 2, w[4], now), 1);
});

test("指揮官:沒有角色只顯示名字", () => {
  assert.equal(personLabel({ name: "Amy", role: "" }), "Amy");
  assert.equal(personLabel({ name: "Amy" }), "Amy");
  assert.equal(personLabel({ name: "Amy", role: "SRE" }), "Amy(SRE)");
});

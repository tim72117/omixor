// 狀態表的鏡像對齊:domain.ts 的 *_LABEL / *_COLOR / *_ICON 由 ops.ts 的 Meta 表導出,鍵集合必須一致;任何一邊多或少一個鍵就失敗。
import { test } from "node:test";
import assert from "node:assert/strict";
import { ALERT_STATE_COLOR, ALERT_STATE_ICON, ALERT_STATE_LABEL, HEALTH_COLOR, INC_STATUSES, INC_STATUS_COLOR, INC_STATUS_ICON, INC_STATUS_LABEL, RUN_COLOR, RUN_LABEL, SEVERITIES, SEV_COLOR, SEV_ICON, SEV_LABEL } from "../src/models/domain.ts";
import { ALERT_STATE, HEALTH, HEALTH_ORDER, INCIDENT_STATUS, RUN, RUN_ORDER, SEVERITY } from "../src/models/ops.ts";

const keys = (o: object) => Object.keys(o).sort();

test("domain 的鏡像表與 ops 的 Meta 表鍵集合一致", () => {
  const pairs: [string, object, object[]][] = [
    ["RUN", RUN, [RUN_LABEL, RUN_COLOR]],
    ["INCIDENT_STATUS", INCIDENT_STATUS, [INC_STATUS_LABEL, INC_STATUS_COLOR, INC_STATUS_ICON]],
    ["SEVERITY", SEVERITY, [SEV_LABEL, SEV_COLOR, SEV_ICON]],
    ["ALERT_STATE", ALERT_STATE, [ALERT_STATE_LABEL, ALERT_STATE_COLOR, ALERT_STATE_ICON]],
    ["HEALTH", HEALTH, [HEALTH_COLOR]],
  ];
  for (const [name, meta, mirrors] of pairs) for (const m of mirrors) assert.deepEqual(keys(m), keys(meta), name);
});

test("順序陣列與 Meta 表鍵一致;每個 Meta 都有 label 與 color", () => {
  assert.deepEqual([...RUN_ORDER].sort(), keys(RUN));
  assert.deepEqual([...HEALTH_ORDER].sort(), keys(HEALTH));
  assert.deepEqual([...INC_STATUSES].sort(), keys(INCIDENT_STATUS));
  assert.deepEqual([...SEVERITIES].sort(), keys(SEVERITY));
  for (const t of [RUN, INCIDENT_STATUS, SEVERITY, ALERT_STATE, HEALTH] as Record<string, { label: string; color: string }>[])
    for (const m of Object.values(t)) assert.ok(m.label && m.color);
});

test("導出表的值照 Meta 表(舊的手寫值)", () => {
  assert.equal(RUN_LABEL.waitingApproval, "等待核准");
  assert.equal(RUN_COLOR.canceled, "secondary");
  assert.equal(INC_STATUS_ICON.identified, "scope");
  assert.equal(SEV_ICON.critical, "exclamationmark.octagon.fill");
  assert.equal(ALERT_STATE_ICON.silenced, "bell.slash.fill");
  assert.equal(HEALTH_COLOR.maintenance, "blue");
});

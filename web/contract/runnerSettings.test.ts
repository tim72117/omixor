// runner 角色設定的純邏輯:列角色、能不能改、有工作資料夾時不能遠端打開自動執行、修改結果的說明。
import { test } from "node:test";
import assert from "node:assert/strict";
import { autoRunNeedsLocal, blankSetting, changeNote, editBlocked, parseTimeout, sameEditable, settingRows, settingSummary, settleTimeout } from "../src/sections/automation/runnerSettingsModel.ts";

const setting = { ...blankSetting("dev"), autoRun: true, model: "opus", workdir: "~/p", allowBash: true, revision: "ab" };

test("角色清單:以組織的角色為準,沒回報的用預設,配上最近的修改", () => {
  const change = { id: "c1", agentId: "pm", status: "pending" } as any;
  const rows = settingRows([{ id: "dev", name: "開發" }, { id: "pm", name: "PM" }], { agents: [setting, blankSetting("gone")], changes: [change] });
  assert.deepEqual(rows.map((r) => [r.id, r.setting.revision, r.change?.id]), [["dev", "ab", undefined], ["pm", "", "c1"]]);
  assert.equal(settingSummary(rows[0].setting), "自動執行 · opus · 資料夾 ~/p(含 Bash) · 逾時 30 分");
  assert.equal(settingSummary(rows[1].setting), "手動 · 預設模型 · 只用 omixor 工具 · 逾時 30 分");
});

test("能不能改:舊版、不是擁有者、離線、沒允許遠端都不行", () => {
  const ok = { supported: true, online: true, remoteControl: true, isOwner: true };
  assert.equal(editBlocked(ok), undefined);
  for (const k of ["supported", "online", "remoteControl", "isOwner"] as const) assert.ok(editBlocked({ ...ok, [k]: false }), k);
});

test("有工作資料夾而且目前關著:自動執行只能在本機打開;已經開著的可以改其他欄位", () => {
  assert.equal(autoRunNeedsLocal({ workdir: "~/p", autoRun: false }), true);
  assert.equal(autoRunNeedsLocal({ workdir: "~/p", autoRun: true }), false);
  assert.equal(autoRunNeedsLocal({ workdir: "", autoRun: false }), false);
  assert.equal(sameEditable(setting, { ...setting }), true);
  assert.equal(sameEditable(setting, { ...setting, effort: "low" }), false);
});

test("修改結果的說明", () => {
  const c = { id: "c", agentId: "dev", at: "", autoRun: false, model: "", effort: "", timeoutMinutes: 5 };
  assert.equal(changeNote({ ...c, status: "pending" }).label, "等待套用");
  assert.equal(changeNote({ ...c, status: "applied" }).label, "已套用");
  assert.ok(changeNote({ ...c, status: "conflict" }).label.includes("本機"));
  assert.ok(changeNote({ ...c, status: "rejected", reason: "localOnly" }).detail!.includes("工作資料夾"));
  assert.equal(changeNote({ ...c, status: "expired" }).color, "gray");
});

test("逾時輸入:清空與打到一半不代填;無效不能送;離開欄位才收進範圍", () => {
  // 清掉再打 45:每一步都保留使用者的字串
  for (const raw of ["", "4", "45"]) assert.equal(settleTimeout(raw), raw);
  assert.deepEqual(["", " ", "0", "481", "1.5", "-3", "abc"].map(parseTimeout), Array(7).fill(undefined));
  assert.deepEqual(["1", "45", "480"].map(parseTimeout), [1, 45, 480]);
  assert.deepEqual(["0", "999", "1.5", "", "abc"].map(settleTimeout), ["1", "480", "2", "", "abc"]);
});

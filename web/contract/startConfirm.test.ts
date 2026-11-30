// 網頁「開始」確認框:角色定義和那台核可的版本不一樣一定要提醒;沒有 digest 不能開始;內容不截斷
import { test } from "node:test";
import assert from "node:assert/strict";
import { partHeading, partText, roleNotice, roleSections, startBlocked } from "../src/sections/automation/startModel.ts";

const setting = { agentId: "dev", autoRun: false, model: "", effort: "", timeoutMinutes: 30, workdir: "~/w", allowBash: false, revision: "ab" };

test("角色定義改過或沒核可都要提醒,和 autoRun 開不開無關", () => {
  assert.equal(roleNotice([{ ...setting, approvedRole: "r1" }], "dev", "r1"), null);
  const changed = roleNotice([{ ...setting, approvedRole: "r1" }], "dev", "r2");
  assert.ok(changed?.elevated && changed.text.includes("角色定義改過"));
  assert.ok(roleNotice([setting], "dev", "r2")?.text.includes("沒有在這台電腦核可過"));
  assert.equal(roleNotice([], "dev", "r2")?.elevated, false);
});

test("沒有 digest 不能開始;看不到的內容標明;長內容整份呈現", () => {
  assert.equal(startBlocked({ digest: "x" }), "");
  assert.notEqual(startBlocked({ digest: "" }), "");
  const long = "字".repeat(5000);
  assert.equal(partText({ kind: "note", ref: "T-1", text: long }), long);
  assert.equal(partText({ kind: "body", ref: "ISS-1", text: "", hidden: true }), "[你沒有權限看這段內容]");
  assert.equal(partHeading({ kind: "comment", ref: "ISS-1", author: "bob@x", text: "" }), "ISS-1 · 留言 · bob@x");
  const agent = { id: "dev", name: "工程師", role: "", symbol: "", color: "", instructions: long, active: true, routines: [], docAccess: {} };
  assert.equal(roleSections({ agent })[1].text, long);
});

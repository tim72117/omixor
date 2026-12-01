// 編輯角色的衝突處理:儲存帶 baseRevision、認得 409、併入別人的修改時保留我改過的欄位
import { test } from "node:test";
import assert from "node:assert/strict";
import * as agents from "../src/server/agents.ts";
import { ApiError } from "../src/lib/http.ts";
import { agentConflict, agentDraft, conflictText, rebaseAgentDraft, rebasedText } from "../src/sections/automation/agentModel.ts";
import type { Agent } from "../src/models/domain.ts";
import { make } from "./serverHarness.ts";

const routine = { id: "r1", title: "每日", instructions: "", kind: "daily" as const, hour: 9, minute: 0, weekday: 2, everyHours: 6, priority: "normal" as const, enabled: true };
const base: Agent = { id: "bot", name: "小幫手", role: "r", symbol: "s", color: "blue", instructions: "原本", active: true, routines: [routine], docAccess: { a: "read", b: "write" }, revision: "v1" };

test("saveAgent:帶 baseRevision;409 照丟、不重讀", async () => {
  const URL_ = "/api/orgs/b/agents";
  const a = make("b", { [URL_]: new ApiError("x", 409, { code: "agentChanged", current: { ...base, revision: "v2" } }) });
  const err = await agents.saveAgent({ ...base, baseRevision: "v1" }).catch((e) => e);
  assert.equal(agentConflict(err)?.current?.revision, "v2");
  assert.ok(a.calls[a.calls.length - 1].endsWith('"baseRevision":"v1"}'));
  assert.ok(!a.calls[a.calls.length - 1].includes('"revision"'));
  assert.equal(a.writes(), 0);
});

test("agentConflict:只認這一種 409;刪掉的沒有 current,訊息不同", () => {
  assert.equal(agentConflict(new ApiError("x", 409, { code: "agentHasTasks" })), undefined);
  assert.equal(agentConflict(new ApiError("x", 403)), undefined);
  assert.deepEqual(agentConflict(new ApiError("x", 409, { code: "agentChanged" })), { current: undefined });
  assert.ok(conflictText({}).includes("刪除"));
  assert.ok(conflictText({ current: base }).includes("改過"));
});

test("併入:我沒改的用最新的,我改過的保留,兩邊都改的列出來", () => {
  const draft = { ...agentDraft(base), instructions: "我改的", name: "我的名字" };
  const latest: Agent = { ...base, role: "別人改的", name: "別人的名字", docAccess: { b: "write", a: "read" }, revision: "v2" };
  const r = rebaseAgentDraft(base, draft, latest);
  assert.deepEqual([r.draft.instructions, r.draft.name, r.draft.role, r.draft.revision], ["我改的", "我的名字", "別人改的", "v2"]);
  assert.deepEqual(r.clashes, ["名稱"]);
  assert.ok(rebasedText(r.clashes).includes("「名稱」"));
});

test("併入:排程時間與 key 順序不算修改;兩邊改成一樣不算衝突", () => {
  const draft = { ...agentDraft(base), role: "同一句", docAccess: { b: "write" as const, a: "read" as const } };
  const latest: Agent = { ...base, role: "同一句", routines: [{ ...routine, lastRunAt: "t" }], docAccess: { a: "write" }, revision: "v2" };
  const r = rebaseAgentDraft(base, draft, latest);
  assert.deepEqual(r.clashes, []);
  assert.deepEqual(r.draft.docAccess, { a: "write" });
  assert.equal(r.draft.routines[0].lastRunAt, "t");
  assert.ok(rebasedText(r.clashes).includes("併入"));
});

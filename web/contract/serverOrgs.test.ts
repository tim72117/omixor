// 組織的建立與外觀修改(src/server/orgs.ts)與「能不能新增組織」(src/auth/orgRights.ts)
import { test } from "node:test";
import assert from "node:assert/strict";
import { canCreateOrg } from "../src/auth/orgRights.ts";
import { createOrg, orgIndex, slugOf, updateOrg } from "../src/server/orgs.ts";
import { orgMembers } from "../src/server/members.ts";
import { ApiError } from "../src/lib/http.ts";
import { make, statusOf } from "./serverHarness.ts";

test("建立組織:id 由名稱產生、送到 POST /api/orgs;是寫入;id 撞到就加尾巴重試", async () => {
  const a = make("a", { "/api/orgs": { id: "new-lab", name: "New Lab" } });
  const r = await createOrg({ name: " New Lab ", symbol: "star", color: "teal", junk: 1 } as any);
  assert.equal(a.writes(), 1);
  assert.equal(r.id, "new-lab");
  assert.ok(a.calls.includes('POST /api/orgs {"id":"new-lab","name":"New Lab","symbol":"star","color":"teal"}'), a.calls.join("\n"));
  assert.equal(await statusOf(createOrg({ name: "  " })), 400);

  const dup = make("a", { "/api/orgs": new ApiError("組織 lab 已經存在", 409) });
  assert.equal(await statusOf(createOrg({ name: "lab" })), 409);
  assert.equal(dup.calls.filter((c) => c.startsWith("POST /api/orgs ")).length, 4); // 第一次 + 重試 3 次
  assert.equal(dup.writes(), 0);
  const forbidden = make("a", { "/api/orgs": new ApiError("要 omixor 伺服器管理員才能做", 403) });
  assert.equal(await statusOf(createOrg({ name: "lab" })), 403);
  assert.equal(forbidden.calls.filter((c) => c.startsWith("POST /api/orgs ")).length, 1); // 403 不重試
});

test("slugOf:英數字小寫、其他換成 -;全是中文回空字串(建立時改用 org-<隨機>)", async () => {
  assert.equal(slugOf("My Team 2"), "my-team-2");
  assert.equal(slugOf("  --A__b--  "), "a-b");
  assert.equal(slugOf("新產品實驗室"), "");
  const a = make("a", { "/api/orgs": { id: "x" } });
  await createOrg({ name: "新產品" });
  const m = /POST \/api\/orgs \{"id":"(org-[a-z0-9]{4})"/.exec(a.calls.join("\n"));
  assert.ok(m, a.calls.join("\n"));
});

test("改組織外觀:只送四個欄位到 PUT /api/orgs/{id}(不送 id、建立時間、myRole)", async () => {
  const a = make("b", { "/api/orgs/b": { id: "b", name: "新" } });
  await updateOrg("b", { id: "b", name: "新", symbol: "star", color: "teal", note: "", createdAt: "2020-01-01T00:00:00Z", myRole: "admin" } as any);
  assert.equal(a.writes(), 1);
  assert.ok(a.calls.includes('PUT /api/orgs/b {"name":"新","symbol":"star","color":"teal","note":""}'), a.calls.join("\n"));
  const denied = make("a", { "/api/orgs/a": new ApiError("要組織 a 的管理員才能做", 403) });
  assert.equal(await statusOf(updateOrg("a", { name: "x" })), 403);
  assert.equal(denied.writes(), 0);
});

test("沒有任何組織:清單是空的(OrgGate 依旗標顯示建立或說明),組織範圍的呼叫 403;可以建第一個", async () => {
  const a = make("", { "/api/orgs": [] });
  const v = await orgIndex();
  assert.deepEqual([v.orgs, v.current], [[], ""]);
  assert.equal(await statusOf(orgMembers()), 403);
  await createOrg({ name: "First" });
  assert.equal(a.writes(), 1);
  assert.ok(a.calls.includes('POST /api/orgs {"id":"first","name":"First"}'), a.calls.join("\n"));
});

test("canCreateOrg:只有登入中的伺服器管理員", () => {
  const user = (serverAdmin: boolean) => ({ id: "u", name: "n", serverAdmin });
  assert.equal(canCreateOrg({ loggedIn: true, user: user(true) }), true);
  assert.equal(canCreateOrg({ loggedIn: true, user: user(false) }), false);
  assert.equal(canCreateOrg({ loggedIn: false }), false);
  assert.equal(canCreateOrg(undefined), false);
});

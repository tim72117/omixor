// 組織的建立與外觀修改(src/server/orgs.ts)與「能不能新增組織」(src/auth/orgRights.ts)
import { test } from "node:test";
import assert from "node:assert/strict";
import { canCreateOrg } from "../src/auth/orgRights.ts";
import { slugOf } from "../src/server/orgs.ts";
import { ApiError } from "../src/lib/http.ts";
import { make, statusOf } from "./serverHarness.ts";

test("org_create:id 由名稱產生、送到 POST /api/orgs;是寫入(做完重讀);id 撞到就加尾巴重試", async () => {
  const a = make("a", { "/api/orgs": { id: "new-lab", name: "New Lab" } });
  const r = await a.adapter.post("/api/action/org_create", { name: " New Lab ", symbol: "star", color: "teal", template: "blank", switch: true, junk: 1 });
  assert.equal(r.write, true);
  assert.equal((r.data as any).id, "new-lab");
  assert.ok(a.calls.includes('POST /api/orgs {"id":"new-lab","name":"New Lab","symbol":"star","color":"teal"}'), a.calls.join("\n"));
  assert.equal(await statusOf(a.adapter.post("/api/action/org_create", { name: "  " })), 400);
  assert.equal(await statusOf(a.adapter.post("/api/action/org_create", { name: "x", template: "copyCurrent" })), 400);

  const dup = make("a", { "/api/orgs": new ApiError("組織 lab 已經存在", 409) });
  assert.equal(await statusOf(dup.adapter.post("/api/action/org_create", { name: "lab" })), 409);
  assert.equal(dup.calls.filter((c) => c.startsWith("POST /api/orgs ")).length, 4); // 第一次 + 重試 3 次
  const forbidden = make("a", { "/api/orgs": new ApiError("要 omixor 伺服器管理員才能做", 403) });
  assert.equal(await statusOf(forbidden.adapter.post("/api/action/org_create", { name: "lab" })), 403);
  assert.equal(forbidden.calls.filter((c) => c.startsWith("POST /api/orgs ")).length, 1); // 403 不重試
});

test("slugOf:英數字小寫、其他換成 -;全是中文回空字串(adapter 改用 org-<隨機>)", () => {
  assert.equal(slugOf("My Team 2"), "my-team-2");
  assert.equal(slugOf("  --A__b--  "), "a-b");
  assert.equal(slugOf("新產品實驗室"), "");
  const a = make("a", { "/api/orgs": { id: "x" } });
  return a.adapter.post("/api/action/org_create", { name: "新產品" }).then(() => {
    const m = /POST \/api\/orgs \{"id":"(org-[a-z0-9]{4})"/.exec(a.calls.join("\n"));
    assert.ok(m, a.calls.join("\n"));
  });
});

test("org_update:只送四個外觀欄位到 PUT /api/orgs/{id}(不送 id、建立時間、myRole)", async () => {
  const a = make("b", { "/api/orgs/b": { id: "b", name: "新" } });
  const r = await a.adapter.post("/api/action/org_update", { id: "b", name: "新", symbol: "star", color: "teal", note: "", createdAt: "2020-01-01T00:00:00Z", myRole: "admin" });
  assert.equal(r.write, true);
  assert.ok(a.calls.includes('PUT /api/orgs/b {"name":"新","symbol":"star","color":"teal","note":""}'), a.calls.join("\n"));
  assert.equal(await statusOf(a.adapter.post("/api/action/org_update", { name: "x" })), 400);
  const denied = make("a", { "/api/orgs/a": new ApiError("要組織 a 的管理員才能做", 403) });
  assert.equal(await statusOf(denied.adapter.post("/api/action/org_update", { id: "a", name: "x" })), 403);
});

test("刪除與系統工作組織沒有後端", async () => {
  const a = make("b");
  for (const name of ["org_delete", "system_org_set"]) assert.equal(await statusOf(a.adapter.post("/api/action/" + name, { id: "b" })), 404, name);
  assert.equal(a.calls.length, 0);
});

test("沒有任何組織:orgs view 是空清單(OrgGate 依旗標顯示建立或說明),組織範圍的呼叫 403;建好第一個後就有", async () => {
  const a = make("", { "/api/orgs": [] });
  const v = (await a.adapter.get("/api/view/orgs")) as any;
  assert.deepEqual([v.orgs, v.current], [[], ""]);
  assert.equal(await statusOf(a.adapter.get("/api/view/members")), 403);
  const made = await a.adapter.post("/api/action/org_create", { name: "First", switch: true });
  assert.equal(made.write, true);
  assert.ok(a.calls.includes('POST /api/orgs {"id":"first","name":"First"}'), a.calls.join("\n"));
});

test("canCreateOrg:只有登入中的伺服器管理員", () => {
  const user = (serverAdmin: boolean) => ({ id: "u", name: "n", serverAdmin });
  assert.equal(canCreateOrg({ loggedIn: true, user: user(true) }), true);
  assert.equal(canCreateOrg({ loggedIn: true, user: user(false) }), false);
  assert.equal(canCreateOrg({ loggedIn: false }), false);
  assert.equal(canCreateOrg(undefined), false);
});

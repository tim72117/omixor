// 設定的成員與組織層功能開關的資料層;組織的建立、改名、刪除沒有後端
import { test } from "node:test";
import assert from "node:assert/strict";
import { backendHas, setCapabilities } from "../src/server/scope.ts";
import { ApiError } from "../src/lib/http.ts";
import { make, statusOf } from "./serverHarness.ts";

const M = "/api/orgs/b/members";
const S = "/api/orgs/b/system";

test("members view:成員清單與是否能改(管理員);讀不到放進 error", async () => {
  const a = make("b", { [M]: [{ email: "x@y", role: "admin" }] });
  assert.deepEqual(await a.adapter.get("/api/view/members"), { org: "b", canEdit: true, members: [{ email: "x@y", role: "admin" }] });
  const member = make("a", { "/api/orgs/a/members": [] });
  assert.equal(((await member.adapter.get("/api/view/members")) as any).canEdit, false);
  const bad = make("b", { [M]: new ApiError("你不是組織 b 的成員", 403) });
  const v = (await bad.adapter.get("/api/view/members")) as any;
  assert.deepEqual([v.members, v.error], [[], "你不是組織 b 的成員"]);
});

test("成員的新增、改角色、移除:路由與只送的欄位;核心的 403 照丟;都是寫入", async () => {
  const a = make("b", { [M]: new ApiError("還不是伺服器的使用者:只有伺服器管理員可以新增使用者", 403) });
  assert.equal(await statusOf(a.adapter.post("/api/action/member_save", { email: "n@x", role: "member" })), 403);
  assert.ok(a.calls.includes(`POST ${M} {"email":"n@x","role":"member"}`));
  const b = make("b");
  const save = await b.adapter.post("/api/action/member_save", { email: "a@x", role: "admin", extra: 1 });
  assert.equal(save.write, true);
  assert.ok(b.calls.includes(`POST ${M} {"email":"a@x","role":"admin"}`));
  assert.equal((await b.adapter.post("/api/action/member_remove", { email: "a@x" })).write, true);
  assert.ok(b.calls.includes(`POST ${M}/remove {"email":"a@x"}`));
});

test("system view:canEdit 由核心決定(不再固定唯讀);system_save 送功能與重設、回最新的 view;組織換了就 409", async () => {
  const core = { features: [{ key: "development.repos" }], saved: true, canEdit: true };
  const a = make("b", { [S]: core, "/api/modules": [{ id: "integrations" }] });
  const v = (await a.adapter.get("/api/view/system")) as any;
  assert.deepEqual([v.canEdit, v.org, v.source, v.modules], [true, "b", "core", ["integrations"]]);
  const ro = make("a", { "/api/orgs/a/system": { features: [], canEdit: false } });
  assert.equal(((await ro.adapter.get("/api/view/system")) as any).canEdit, false);
  const saved = await a.adapter.post("/api/action/system_save", { org: "b", features: { "development.repos": false }, reset: ["x"], junk: 1 });
  assert.equal(saved.write, true);
  assert.ok(a.calls.includes(`POST ${S} {"features":{"development.repos":false},"reset":["x"]}`));
  assert.equal((saved.data as any).canEdit, true);
  const n = a.calls.length;
  assert.equal(await statusOf(a.adapter.post("/api/action/system_save", { org: "a", features: {} })), 409);
  assert.equal(a.calls.length, n); // 沒送請求
  const reload = await a.adapter.post("/api/action/system_reload", {});
  assert.deepEqual([reload.write, (reload.data as any).org], [false, "b"]);
});

test("組織的刪除沒有後端(瀏覽器不開;建立與改外觀見 serverOrgs.test.ts);能力清單有成員、組織、功能", async () => {
  const a = make("b");
  for (const name of ["org_delete", "system_org_set"]) assert.equal(await statusOf(a.adapter.post("/api/action/" + name, {})), 404, name);
  setCapabilities({ sections: ["settings"], devTabs: [], tabs: { settings: ["repos", "members", "orgs", "features"] } });
  for (const t of ["repos", "members", "orgs", "features"]) assert.ok(backendHas("settings." + t), t);
  for (const t of ["team", "connections", "ai", "integrations"]) assert.ok(!backendHas("settings." + t), t);
  setCapabilities(undefined);
});

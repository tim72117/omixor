// 伺服器管理員的帳號與稽核、系統層功能開關、專案成員與倉庫連結的資料層,以及功能清單隱藏沒有畫面的項目
import { test } from "node:test";
import assert from "node:assert/strict";
import { listedFeatures } from "../src/featureFlags.ts";
import { setCapabilities } from "../src/server/scope.ts";
import { ApiError } from "../src/lib/http.ts";
import { make, statusOf } from "./serverHarness.ts";

const S = "/api/orgs/b/system";
const SF = "/api/system/features";

test("使用者清單與稽核紀錄是讀取;停用、撤銷授權是寫入,只送需要的欄位;403 照丟", async () => {
  const a = make("b", { "/api/admin/users": [{ id: "u1" }], "/api/admin/audit?limit=500": [{ id: 1 }] });
  assert.deepEqual(await a.adapter.get("/api/view/admin_users"), [{ id: "u1" }]);
  const audit = await a.adapter.post("/api/action/audit_list", { limit: 500 });
  assert.deepEqual([audit.write, audit.data], [false, [{ id: 1 }]]);
  const off = await a.adapter.post("/api/action/user_set_disabled", { email: "a@x", disabled: true, role: "admin" });
  assert.equal(off.write, true);
  assert.ok(a.calls.includes('POST /api/admin/users/disable {"email":"a@x","disabled":true}'));
  assert.equal((await a.adapter.post("/api/action/user_oauth_revoke", { email: "a@x" })).write, true);
  assert.ok(a.calls.includes('POST /api/admin/users/oauth-revoke {"email":"a@x"}'));
  const denied = make("b", { "/api/admin/users/disable": new ApiError("網頁版的登入不能做這個操作", 403) });
  assert.equal(await statusOf(denied.adapter.post("/api/action/user_set_disabled", { email: "a@x", disabled: true })), 403);
});

test("認證狀態是讀取;LDAP 連線測試不改資料、不帶任何輸入;403 照丟", async () => {
  const a = make("b", { "/api/admin/auth": { ldap: null }, "/api/admin/auth/test": { ok: true, message: "連線成功" } });
  assert.deepEqual(await a.adapter.get("/api/view/admin_auth"), { ldap: null });
  const t = await a.adapter.post("/api/action/auth_ldap_test", { url: "ldap://evil", password: "x" });
  assert.equal(t.write, false);
  assert.ok(a.calls.includes("POST /api/admin/auth/test {}"), a.calls.join("\n"));
  const denied = make("b", { "/api/admin/auth/test": new ApiError("網頁版的登入不能做這個操作", 403) });
  assert.equal(await statusOf(denied.adapter.post("/api/action/auth_ldap_test", {})), 403);
});

test("系統層功能:能力清單有「系統」頁才讀;存檔打系統層路由;讀不到放進 server.error", async () => {
  const core = { features: [], saved: false, canEdit: true };
  const member = make("b", { [S]: core });
  setCapabilities({ sections: ["settings"], devTabs: [] });
  assert.equal(((await member.adapter.get("/api/view/system")) as any).server, undefined);
  assert.ok(!member.calls.some((c) => c.includes(SF)));

  setCapabilities({ sections: ["settings", "system"], devTabs: [] });
  const a = make("b", { [S]: core, [SF]: { features: [{ key: "channels" }], saved: true, canEdit: true } });
  const v = (await a.adapter.get("/api/view/system")) as any;
  assert.deepEqual([v.server.source, v.server.canEdit, v.server.features.length], ["core", true, 1]);
  const saved = await a.adapter.post("/api/action/server_features_save", { features: { channels: false }, junk: 1 });
  assert.equal(saved.write, true);
  assert.ok(a.calls.includes(`POST ${SF} {"features":{"channels":false}}`));
  const bad = make("b", { [S]: core, [SF]: new ApiError("壞了", 500) });
  const w = (await bad.adapter.get("/api/view/system")) as any;
  assert.deepEqual([w.source, w.server.source, w.server.error, w.server.canEdit], ["core", "fallback", "壞了", false]);
  setCapabilities(undefined);
});

test("專案成員與倉庫連結:路由、欄位、哪些是寫入", async () => {
  const P = "/api/orgs/b/projects/PRJ-1";
  const a = make("b", { [`${P}/members`]: [], [`${P}/repos`]: { id: "PRJ-1" } });
  const list = await a.adapter.post("/api/action/project_members", { id: "PRJ-1" });
  assert.equal(list.write, false);
  assert.ok(a.calls.includes(`GET ${P}/members`));
  const link = await a.adapter.post("/api/action/project_repo_link", { id: "PRJ-1", repo: "a/b" });
  assert.deepEqual([link.write, (link.data as any).repos], [true, []]);
  assert.ok(a.calls.includes(`POST ${P}/repos {"repo":"a/b"}`));
  for (const [name, call] of [
    ["project_member_set", `POST ${P}/members {"actor":"user:a@x","role":"admin"}`],
    ["project_member_remove", `POST ${P}/members/remove {"actor":"user:a@x"}`],
  ] as const) {
    const args = name === "project_member_set" ? { id: "PRJ-1", actor: "user:a@x", role: "admin" } : { id: "PRJ-1", actor: "user:a@x" };
    const b = make("b");
    assert.equal((await b.adapter.post("/api/action/" + name, args)).write, true);
    assert.ok(b.calls.includes(call), b.calls.join("\n"));
  }
  const c = make("b");
  assert.equal((await c.adapter.post("/api/action/project_repo_unlink", { id: "PRJ-1", repo: "a/b" })).write, true);
  assert.ok(c.calls.includes(`POST ${P}/repos/delete {"repo":"a/b"}`));
});

test("專案改回公開:restricted false 照送(不能被當成沒給)", async () => {
  const a = make("b", { "/api/orgs/b/projects/PRJ-1": { id: "PRJ-1" } });
  await a.adapter.post("/api/action/project_update", { id: "PRJ-1", restricted: false });
  assert.ok(a.calls.includes('PUT /api/orgs/b/projects/PRJ-1 {"restricted":false}'), a.calls.join("\n"));
});

test("功能清單:沒有畫面的不列;分頁全部沒有畫面的頁面也不列;沒有分頁的頁面照列", () => {
  const items = [
    { key: "overview" },
    { key: "pipelines" }, { key: "pipelines.runs", parent: "pipelines" },
    { key: "monitoring" }, { key: "monitoring.alerts", parent: "monitoring" }, { key: "monitoring.visitors", parent: "monitoring" },
    { key: "channels" }, { key: "assistant" }, { key: "familyAssistant" },
  ];
  assert.deepEqual(listedFeatures(items).map((f) => f.key), ["monitoring", "monitoring.visitors", "channels", "familyAssistant"]);
});

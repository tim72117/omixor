// 伺服器管理員的帳號與稽核、系統層功能開關、專案成員與倉庫連結的資料層,以及功能清單隱藏沒有畫面的項目
import { test } from "node:test";
import assert from "node:assert/strict";
import { listedFeatures } from "../src/featureFlags.ts";
import { setCapabilities } from "../src/server/scope.ts";
import { ApiError } from "../src/lib/http.ts";
import * as projects from "../src/server/projects.ts";
import { auditLog, authStatus, listUsers, revokeUserOAuth, setUserDisabled, testAuthConnection } from "../src/server/admin.ts";
import { saveServerFeatures, systemView } from "../src/server/system.ts";
import { make, statusOf } from "./serverHarness.ts";

const S = "/api/orgs/b/system";
const SF = "/api/system/features";

test("使用者清單與稽核紀錄是讀取;停用、撤銷授權是寫入,只送需要的欄位;403 照丟", async () => {
  const a = make("b", { "/api/admin/users": [{ id: "u1" }], "/api/admin/audit?limit=500": [{ id: 1 }] });
  assert.deepEqual(await listUsers(), [{ id: "u1" }] as any);
  assert.deepEqual(await auditLog(500), [{ id: 1 }] as any);
  assert.equal(a.writes(), 0);
  await setUserDisabled("a@x", true);
  assert.ok(a.calls.includes('POST /api/admin/users/disable {"email":"a@x","disabled":true}'));
  await revokeUserOAuth("a@x");
  assert.ok(a.calls.includes('POST /api/admin/users/oauth-revoke {"email":"a@x"}'));
  assert.equal(a.writes(), 2);
  const denied = make("b", { "/api/admin/users/disable": new ApiError("網頁版的登入不能做這個操作", 403) });
  assert.equal(await statusOf(setUserDisabled("a@x", true)), 403);
  assert.equal(denied.writes(), 0);
});

test("認證狀態是讀取;LDAP 連線測試不改資料、不帶任何輸入;403 照丟", async () => {
  const a = make("b", { "/api/admin/auth": { ldap: null }, "/api/admin/auth/test": { ok: true, message: "連線成功" } });
  assert.deepEqual(await authStatus(), { ldap: null } as any);
  assert.equal((await testAuthConnection()).ok, true);
  assert.equal(a.writes(), 0);
  assert.ok(a.calls.includes("POST /api/admin/auth/test {}"), a.calls.join("\n"));
  make("b", { "/api/admin/auth/test": new ApiError("網頁版的登入不能做這個操作", 403) });
  assert.equal(await statusOf(testAuthConnection()), 403);
});

test("系統層功能:能力清單有「系統」頁才讀;存檔打系統層路由;讀不到放進 server.error", async () => {
  const core = { features: [], saved: false, canEdit: true };
  const member = make("b", { [S]: core });
  setCapabilities({ sections: ["settings"], devTabs: [] });
  assert.equal((await systemView()).server, undefined);
  assert.ok(!member.calls.some((c) => c.includes(SF)));

  setCapabilities({ sections: ["settings", "system"], devTabs: [] });
  const a = make("b", { [S]: core, [SF]: { features: [{ key: "channels" }], saved: true, canEdit: true } });
  const v = await systemView();
  assert.deepEqual([v.server!.source, v.server!.canEdit, v.server!.features.length], ["core", true, 1]);
  await saveServerFeatures({ features: { channels: false }, junk: 1 } as any);
  assert.equal(a.writes(), 1);
  assert.ok(a.calls.includes(`POST ${SF} {"features":{"channels":false}}`));
  make("b", { [S]: core, [SF]: new ApiError("壞了", 500) });
  const w = await systemView();
  assert.deepEqual([w.source, w.server!.source, w.server!.error, w.server!.canEdit], ["core", "fallback", "壞了", false]);
  setCapabilities(undefined);
});

test("專案成員與倉庫連結:路由、欄位、哪些是寫入", async () => {
  const P = "/api/orgs/b/projects/PRJ-1";
  const a = make("b", { [`${P}/members`]: [], [`${P}/repos`]: { id: "PRJ-1" } });
  await projects.listProjectMembers("PRJ-1");
  assert.equal(a.writes(), 0);
  assert.ok(a.calls.includes(`GET ${P}/members`));
  const link = await projects.linkProjectRepo("PRJ-1", "a/b");
  assert.deepEqual([a.writes(), link.repos], [1, []]);
  assert.ok(a.calls.includes(`POST ${P}/repos {"repo":"a/b"}`));
  for (const [run, call] of [
    [() => projects.setProjectMember("PRJ-1", "user:a@x", "admin"), `POST ${P}/members {"actor":"user:a@x","role":"admin"}`],
    [() => projects.removeProjectMember("PRJ-1", "user:a@x"), `POST ${P}/members/remove {"actor":"user:a@x"}`],
    [() => projects.unlinkProjectRepo("PRJ-1", "a/b"), `POST ${P}/repos/delete {"repo":"a/b"}`],
  ] as const) {
    const b = make("b");
    await run();
    assert.equal(b.writes(), 1);
    assert.ok(b.calls.includes(call), b.calls.join("\n"));
  }
});

test("專案改回公開:restricted false 照送(不能被當成沒給)", async () => {
  const a = make("b", { "/api/orgs/b/projects/PRJ-1": { id: "PRJ-1" } });
  await projects.updateProject("PRJ-1", { restricted: false });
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

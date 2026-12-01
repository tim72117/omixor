// 設定的成員與組織層功能開關的資料層
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { backendHas, setCapabilities } from "../src/server/scope.ts";
import { ApiError } from "../src/lib/http.ts";
import { make, statusOf } from "./serverHarness.ts";
import { orgMembers, removeMember, saveMember } from "../src/server/members.ts";
import { saveOrgFeatures, systemView } from "../src/server/system.ts";

const M = "/api/orgs/b/members";
const S = "/api/orgs/b/system";

test("成員清單:帶是否能改(管理員);讀不到放進 error", async () => {
  make("b", { [M]: [{ email: "x@y", role: "admin" }] });
  assert.deepEqual(await orgMembers(), { org: "b", canEdit: true, members: [{ email: "x@y", role: "admin" }] as any });
  make("a", { "/api/orgs/a/members": [] });
  assert.equal((await orgMembers()).canEdit, false);
  make("b", { [M]: new ApiError("你不是組織 b 的成員", 403) });
  const v = await orgMembers();
  assert.deepEqual([v.members, v.error], [[], "你不是組織 b 的成員"]);
});

test("成員的新增、改角色、移除:路由與只送的欄位;核心的 403 照丟;都是寫入", async () => {
  const a = make("b", { [M]: new ApiError("還不是伺服器的使用者:只有伺服器管理員可以新增使用者", 403) });
  assert.equal(await statusOf(saveMember("n@x", "member")), 403);
  assert.ok(a.calls.includes(`POST ${M} {"email":"n@x","role":"member"}`));
  assert.equal(a.writes(), 0);
  const b = make("b");
  await saveMember("a@x", "admin");
  assert.ok(b.calls.includes(`POST ${M} {"email":"a@x","role":"admin"}`));
  await removeMember("a@x");
  assert.ok(b.calls.includes(`POST ${M}/remove {"email":"a@x"}`));
  assert.equal(b.writes(), 2);
});

test("功能開關:canEdit 由核心決定;存檔送功能與重設、回最新的內容;組織換了就 409", async () => {
  const core = { features: [{ key: "development.repos" }], saved: true, canEdit: true };
  const a = make("b", { [S]: core, "/api/modules": [{ id: "integrations" }] });
  const v = await systemView();
  assert.deepEqual([v.canEdit, v.org, v.source, v.modules], [true, "b", "core", ["integrations"]]);
  make("a", { "/api/orgs/a/system": { features: [], canEdit: false } });
  assert.equal((await systemView()).canEdit, false);
  const w = make("b", { [S]: core });
  const saved = await saveOrgFeatures("b", { features: { "development.repos": false }, reset: ["x"], junk: 1 } as any);
  assert.equal(w.writes(), 1);
  assert.ok(w.calls.includes(`POST ${S} {"features":{"development.repos":false},"reset":["x"]}`));
  assert.equal(saved.canEdit, true);
  const n = w.calls.length;
  assert.equal(await statusOf(saveOrgFeatures("a", { features: {} })), 409);
  assert.equal(w.calls.length, n); // 沒送請求
  assert.equal(w.writes(), 1);
});

test("能力清單有成員、組織、功能", () => {
  setCapabilities({ sections: ["settings"], devTabs: [], tabs: { settings: ["repos", "members", "orgs", "features"] } });
  for (const t of ["repos", "members", "orgs", "features"]) assert.ok(backendHas("settings." + t), t);
  for (const t of ["team", "connections", "ai", "integrations"]) assert.ok(!backendHas("settings." + t), t);
  setCapabilities(undefined);
});

// 設定頁只留有後端的分頁:每一個都要在伺服器(核心或模組)的能力清單裡,否則永遠不會顯示
test("設定頁的分頁都在伺服器的能力清單裡,而且照能力清單過濾", () => {
  const root = new URL("../../", import.meta.url);
  const view = readFileSync(new URL("web/src/sections/settings/SettingsView.tsx", root), "utf8");
  const modules = readdirSync(new URL("core/modules/", root), { recursive: true }).filter((f) => /\.go$/.test(f) && !f.endsWith("_test.go"));
  const go = [new URL("server/webroutes.go", root), ...modules.map((f) => new URL("core/modules/" + f, root))].map((u) => readFileSync(u, "utf8")).join("\n");
  const caps = [...go.matchAll(/"settings":\s*\{([^}]*)\}/g)].map((m) => m[1]).join(",");
  const panes = [...view.matchAll(/\{ id: "([a-z]+)", title:/g)].map((m) => m[1]);
  assert.ok(panes.length >= 8, "沒掃到設定分頁");
  assert.deepEqual(panes.filter((p) => !caps.includes(`"${p}"`)), []);
  assert.ok(view.includes('backendHas("settings." + p.id)'));
});

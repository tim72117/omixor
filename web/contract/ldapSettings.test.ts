// 設定 › 認證 › LDAP:資料層的路由與欄位,以及表單的純邏輯
import { test } from "node:test";
import assert from "node:assert/strict";
import { ApiError } from "../src/lib/http.ts";
import { ldapDisableRequest, ldapDraft, ldapReauthReady, ldapRequest, ldapSaveRequest, ldapWarnings, needsBindPassword, parseAdmins } from "../src/sections/settings/ldapForm.ts";
import type { LdapSettingsView } from "../src/server/admin.ts";
import { make, statusOf } from "./serverHarness.ts";

const LDAP = "/api/admin/auth/ldap";

const VIEW: LdapSettingsView = {
  source: "stored", editable: true, envVars: [], hasBindPassword: true, canStorePassword: true, active: true, problem: "", warnings: [],
  updatedAt: "2026-11-01T00:00:00Z",
  config: {
    enabled: true, url: "ldaps://dir.example.test:636", startTLS: false, caCert: "", insecureSkipVerify: false,
    bindDN: "cn=svc", baseDN: "dc=x", userFilter: "", userDNTemplate: "", idAttr: "", nameAttr: "", mailAttr: "",
    requiredGroup: "", groupFilter: "", groupBaseDN: "", admins: ["boss"], emailDomain: "", trustMail: false,
  },
};

test("讀取、測試不是寫入,儲存是;只送需要的欄位;沒提供(404)當作沒有、其他錯誤照丟", async () => {
  const a = make("b", { [LDAP]: VIEW, [`${LDAP}/test`]: { ok: true } });
  assert.deepEqual(await a.adapter.get("/api/view/admin_ldap"), VIEW);
  const args = { config: { enabled: true }, bindPassword: "p", testUsername: "u", testPassword: "t", currentUsername: "me", currentPassword: "mine", junk: 1 };
  // 自己的密碼只有儲存才送
  const body = '{"config":{"enabled":true},"bindPassword":"p","testUsername":"u","testPassword":"t"}';
  const saved = body.slice(0, -1) + ',"currentUsername":"me","currentPassword":"mine"}';
  assert.equal((await a.adapter.post("/api/action/ldap_settings_test", args)).write, false);
  assert.equal((await a.adapter.post("/api/action/ldap_settings_save", args)).write, true);
  assert.ok(a.calls.includes(`POST ${LDAP}/test ${body}`), a.calls.join("\n"));
  assert.ok(a.calls.includes(`POST ${LDAP} ${saved}`), a.calls.join("\n"));
  const none = make("b", { [LDAP]: new ApiError("這台伺服器沒有提供 LDAP 設定", 404) });
  assert.equal(await none.adapter.get("/api/view/admin_ldap"), null);
  const denied = make("b", { [LDAP]: new ApiError("網頁版的登入不能做這個操作", 403) });
  assert.equal(await statusOf(denied.adapter.get("/api/view/admin_ldap")), 403);
});

test("表單:密碼欄一開始是空的;送出只帶目前方式的欄位", () => {
  const d = ldapDraft(VIEW);
  assert.deepEqual([d.method, d.bindPassword, d.testPassword, d.admins], ["search", "", "", "boss"]);
  assert.deepEqual(parseAdmins(" Boss, amy,boss  Carol "), ["boss", "amy", "carol"]);
  const direct = ldapRequest({ ...d, method: "direct", config: { ...d.config, userDNTemplate: "%s@x", startTLS: true } });
  assert.deepEqual([direct.config.bindDN, direct.config.userDNTemplate, direct.config.startTLS], ["", "%s@x", false]);
  assert.equal(ldapRequest({ ...d, config: { ...d.config, userDNTemplate: "%s@x" } }).config.userDNTemplate, "");
});

test("表單:網址、TLS、服務帳號改了要重填密碼;其他欄位改了不用", () => {
  const d = ldapDraft(VIEW);
  const change = (patch: Partial<LdapSettingsView["config"]>) => needsBindPassword(VIEW, { ...d, config: { ...d.config, ...patch } });
  assert.equal(change({}), false);
  assert.equal(change({ baseDN: "dc=y" }), false);
  assert.equal(change({ url: "LDAPS://dir.example.test:636/" }), false);
  for (const p of [{ url: "ldaps://evil" }, { insecureSkipVerify: true }, { caCert: "x" }, { bindDN: "cn=other" }]) assert.equal(change(p), true, JSON.stringify(p));
  assert.equal(needsBindPassword(VIEW, { ...d, bindPassword: "new", config: { ...d.config, url: "ldaps://evil" } }), false);
  assert.equal(needsBindPassword({ ...VIEW, hasBindPassword: false }, d), true);
  assert.equal(needsBindPassword(VIEW, { ...d, method: "direct" }), false);
});

test("表單:明文與不驗證憑證要警告", () => {
  assert.equal(ldapWarnings({ url: "ldaps://a", startTLS: false, insecureSkipVerify: false }).length, 0);
  assert.equal(ldapWarnings({ url: "ldap://a", startTLS: true, insecureSkipVerify: false }).length, 0);
  assert.equal(ldapWarnings({ url: "ldap://a", startTLS: false, insecureSkipVerify: true }).length, 2);
});

test("表單:儲存與停用帶本人密碼,測試不帶;沒確認不能儲存", () => {
  const d = { ...ldapDraft(VIEW), currentPassword: "mine" };
  assert.ok(!("currentPassword" in ldapRequest(d)));
  assert.equal(ldapSaveRequest(d).currentPassword, "mine");
  assert.deepEqual(ldapDisableRequest(d), { config: { enabled: false }, currentUsername: "", currentPassword: "mine" });
  const now = Date.parse("2026-11-01T00:00:00Z");
  const pw = { reauth: { method: "password" as const, account: "boss" } };
  assert.equal(ldapReauthReady(pw, d, now), true);
  assert.equal(ldapReauthReady(pw, { ...d, currentPassword: "" }, now), false);
  const recent = { reauth: { method: "recentLogin" as const, until: "2026-11-01T00:05:00Z" } };
  assert.equal(ldapReauthReady(recent, d, now), true);
  assert.equal(ldapReauthReady(recent, d, now + 6 * 60_000), false);
  assert.equal(ldapReauthReady({ reauth: { method: "unavailable" } }, d, now), false);
  assert.equal(ldapReauthReady({}, d, now), false);
});

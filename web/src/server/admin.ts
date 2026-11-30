// 伺服器管理員的帳號、登入方式與稽核紀錄(view admin_users / admin_auth / admin_ldap、action audit_list / user_set_disabled / user_oauth_revoke /
// auth_ldap_test / ldap_settings_save / ldap_settings_test)
// → 核心 /api/admin/*。給 adapter.ts 用。瀏覽器只有伺服器管理員能呼叫(server/webroutes.go 的 serverAdminPatterns);
// 畫面只在能力清單有 settings.users / settings.auth / settings.audit 時顯示。
import type { Call } from "./adapter.ts";
import { pick, query, type Args } from "./args.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES;audit_list、auth_ldap_test 不改畫面上的資料) */
export const ADMIN_WRITES = ["user_set_disabled", "user_oauth_revoke", "ldap_settings_save"];

/** view admin_auth:這台伺服器的登入方式(null = 沒有啟用;core/service/auth_status.go) */
export type AuthStatusView = {
  evoleap: { server: string } | null;
  ldap: {
    server: string; encryption: string; verifyCert: boolean; serviceAccount: boolean; requiredGroup: boolean;
    admins: string[]; emailDomain: string; trustMail: boolean; recheck: boolean;
  } | null;
  gitlab: { server: string } | null;
};
/** action auth_ldap_test 的結果 */
export type AuthCheck = { ok: boolean; message: string };

/** LDAP 登入設定(core/model.LDAPConfig;不含密碼) */
export type LdapConfig = {
  enabled: boolean; url: string; startTLS: boolean; caCert: string; insecureSkipVerify: boolean;
  bindDN: string; baseDN: string; userFilter: string; userDNTemplate: string;
  idAttr: string; nameAttr: string; mailAttr: string;
  requiredGroup: string; groupFilter: string; groupBaseDN: string;
  admins: string[]; emailDomain: string; trustMail: boolean;
};
/** view admin_ldap(core/service/ldap_settings.go);null = 這台伺服器沒有提供 */
export type LdapSettingsView = {
  source: "none" | "env" | "stored"; editable: boolean; envVars: string[]; config: LdapConfig;
  hasBindPassword: boolean; canStorePassword: boolean; active: boolean; problem: string; warnings: string[]; updatedAt: string | null;
  /** 儲存(含停用)前怎麼確認操作者本人(core/service/reauth.go);唯讀時沒有 */
  reauth?: LdapReauth;
};
/** password:輸入目前的密碼(account 是登入的帳號);recentLogin:要剛登入(until 之前);unavailable:不能改 */
export type LdapReauth = { method: "password" | "recentLogin" | "unavailable"; account?: string; until?: string };
/** action ldap_settings_test 的結果 */
export type LdapTestResult = { ok: boolean; message: string; account?: string; name?: string; email?: string; admin: boolean };

const LDAP_ARGS = ["config", "bindPassword", "testUsername", "testPassword"];
/** 儲存才送:操作者本人目前的帳密(測試登入不送) */
const LDAP_SAVE_ARGS = [...LDAP_ARGS, "currentUsername", "currentPassword"];

export async function adminLdapView(call: Call): Promise<LdapSettingsView | null> {
  try {
    return (await call.http.get("/api/admin/auth/ldap"))?.result ?? null;
  } catch (e: any) {
    if (e?.status === 404) return null;
    throw e;
  }
}

export async function adminAuthView(call: Call): Promise<AuthStatusView | undefined> {
  return (await call.http.get("/api/admin/auth"))?.result;
}

/** view admin_users:這台伺服器的使用者 */
export async function adminUsersView(call: Call): Promise<unknown[]> {
  return (await call.http.get("/api/admin/users"))?.result ?? [];
}

/** 不認得的名稱回 undefined */
export async function adminTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "audit_list": return (await call.http.get("/api/admin/audit" + query(args, ["limit"])))?.result ?? [];
    case "user_set_disabled": return call.http.post("/api/admin/users/disable", pick(args, ["email", "disabled"]));
    case "user_oauth_revoke": return call.http.post("/api/admin/users/oauth-revoke", pick(args, ["email"]));
    case "auth_ldap_test": return call.http.post("/api/admin/auth/test", {});
    case "ldap_settings_save": return call.http.post("/api/admin/auth/ldap", pick(args, LDAP_SAVE_ARGS));
    case "ldap_settings_test": return call.http.post("/api/admin/auth/ldap/test", pick(args, LDAP_ARGS));
  }
  return undefined;
}

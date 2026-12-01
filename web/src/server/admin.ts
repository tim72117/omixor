// 伺服器管理員的帳號、登入方式與稽核紀錄 → 核心 /api/admin/*。瀏覽器只有伺服器管理員能呼叫(server/webroutes.go 的 serverAdminPatterns);
// 畫面只在能力清單有 settings.users / settings.auth / settings.audit 時顯示。
import type { ActorView } from "../types.ts";
import { changed, getRoot, postRoot } from "./client.ts";
import { pick, query, type Args } from "./args.ts";
import { listQuery, paramQuery } from "./query.ts";

/** 這台伺服器的登入方式(null = 沒有啟用;core/service/auth_status.go) */
export type AuthStatusView = {
  evoleap: { server: string } | null;
  ldap: {
    server: string; encryption: string; verifyCert: boolean; serviceAccount: boolean; requiredGroup: boolean;
    admins: string[]; emailDomain: string; trustMail: boolean; recheck: boolean;
  } | null;
  gitlab: { server: string } | null;
};
/** 連線測試的結果 */
export type AuthCheck = { ok: boolean; message: string };

/** LDAP 登入設定(core/model.LDAPConfig;不含密碼) */
export type LdapConfig = {
  enabled: boolean; url: string; startTLS: boolean; caCert: string; insecureSkipVerify: boolean;
  bindDN: string; baseDN: string; userFilter: string; userDNTemplate: string;
  idAttr: string; nameAttr: string; mailAttr: string;
  requiredGroup: string; groupFilter: string; groupBaseDN: string;
  admins: string[]; emailDomain: string; trustMail: boolean;
};
/** LDAP 設定的現況(core/service/ldap_settings.go);null = 這台伺服器沒有提供 */
export type LdapSettingsView = {
  source: "none" | "env" | "stored"; editable: boolean; envVars: string[]; config: LdapConfig;
  hasBindPassword: boolean; canStorePassword: boolean; active: boolean; problem: string; warnings: string[]; updatedAt: string | null;
  /** 儲存(含停用)前怎麼確認操作者本人(core/service/reauth.go);唯讀時沒有 */
  reauth?: LdapReauth;
};
/** password:輸入目前的密碼(account 是登入的帳號);recentLogin:要剛登入(until 之前);unavailable:不能改 */
export type LdapReauth = { method: "password" | "recentLogin" | "unavailable"; account?: string; until?: string };
/** 測試登入的結果 */
export type LdapTestResult = { ok: boolean; message: string; account?: string; name?: string; email?: string; admin: boolean };

export type ServerUser = { id: string; email: string; name: string; role: string; disabled: boolean; lastLoginAt?: string };
export type AuditEntry = { id: number; at: string; userId: string; email: string; source?: string; actorRef?: ActorView; action: string; org?: string; detail?: Record<string, unknown> };

/** 這台伺服器的使用者 */
export const listUsers = async (): Promise<ServerUser[]> => (await getRoot("/api/admin/users")) ?? [];
export const usersQuery = listQuery("adminUsers", listUsers);
export const setUserDisabled = (email: string, disabled: boolean) => changed(postRoot("/api/admin/users/disable", { email, disabled }));
/** 撤銷這個人的 MCP(OAuth)授權 */
export const revokeUserOAuth = (email: string) => changed(postRoot<{ revoked?: number }>("/api/admin/users/oauth-revoke", { email }));

export const auditLog = async (limit: number): Promise<AuditEntry[]> => (await getRoot("/api/admin/audit" + query({ limit }, ["limit"]))) ?? [];
export const auditQuery = paramQuery("adminAudit", auditLog);

export const authStatus = (): Promise<AuthStatusView> => getRoot("/api/admin/auth");
export const authStatusQuery = listQuery("adminAuth", authStatus);
/** 用目前生效的設定連一次 LDAP;不改資料、不帶任何輸入 */
export const testAuthConnection = () => postRoot<AuthCheck>("/api/admin/auth/test");

export async function ldapSettings(): Promise<LdapSettingsView | null> {
  try {
    return (await getRoot("/api/admin/auth/ldap")) ?? null;
  } catch (e: any) {
    if (e?.status === 404) return null;
    throw e;
  }
}
export const ldapSettingsQuery = listQuery("adminLdap", ldapSettings);

const LDAP_ARGS = ["config", "bindPassword", "testUsername", "testPassword"];
/** 儲存才送:操作者本人目前的帳密(測試登入不送) */
const LDAP_SAVE_ARGS = [...LDAP_ARGS, "currentUsername", "currentPassword"];

/** 儲存與停用(內容見 sections/settings/ldapForm.ts) */
export const saveLdapSettings = (input: Args) => changed(postRoot("/api/admin/auth/ldap", pick(input, LDAP_SAVE_ARGS)));
export const testLdapLogin = (input: Args) => postRoot<LdapTestResult>("/api/admin/auth/ldap/test", pick(input, LDAP_ARGS));

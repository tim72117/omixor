// 設定 › 認證 › LDAP 表單的純邏輯(不依賴 React,contract 測試直接 import)。規則以後端為準(core/service/ldap_settings*.go),
// 這裡只做提示:警告、要不要重填服務帳號密碼、送出的內容。
import type { LdapConfig, LdapSettingsView } from "../../server/admin.ts";

export type LdapMethod = "search" | "direct";
export type LdapDraft = {
  config: LdapConfig;
  method: LdapMethod;
  /** 管理員名單的原始輸入(逗號或空白分隔) */
  admins: string;
  bindPassword: string;
  testUsername: string;
  testPassword: string;
  /** 操作者本人(儲存前確認用);帳號空白 = 目前登入的帳號 */
  currentUsername: string;
  currentPassword: string;
};

export const LDAP_PRESETS = {
  openldap: { userFilter: "(uid=%s)", idAttr: "uid", nameAttr: "cn", mailAttr: "mail", groupFilter: "(|(member=%s)(uniqueMember=%s))" },
  ad: { userFilter: "(&(objectClass=user)(sAMAccountName=%s))", idAttr: "sAMAccountName", nameAttr: "displayName", mailAttr: "mail", groupFilter: "(&(objectClass=group)(member:1.2.840.113556.1.4.1941:=%s))" },
};

export const parseAdmins = (text: string) => [...new Set(text.split(/[,,\s]+/).map((a) => a.trim().toLowerCase()).filter(Boolean))];

export function ldapDraft(view: LdapSettingsView): LdapDraft {
  return {
    config: { ...view.config },
    method: view.config.userDNTemplate ? "direct" : "search",
    admins: view.config.admins.join(", "),
    bindPassword: "", testUsername: "", testPassword: "", currentUsername: "", currentPassword: "",
  };
}

/** 送出的設定:只帶目前這種找使用者方式的欄位 */
export function ldapRequestConfig(d: LdapDraft): LdapConfig {
  return {
    ...d.config,
    enabled: true,
    admins: parseAdmins(d.admins),
    bindDN: d.method === "search" ? d.config.bindDN : "",
    userDNTemplate: d.method === "direct" ? d.config.userDNTemplate : "",
    startTLS: d.config.startTLS && !/^\s*ldaps:/i.test(d.config.url),
  };
}

export function ldapRequest(d: LdapDraft) {
  return { config: ldapRequestConfig(d), bindPassword: d.bindPassword, testUsername: d.testUsername.trim(), testPassword: d.testPassword };
}

type SelfProof = Pick<LdapDraft, "currentUsername" | "currentPassword">;
const selfProof = (d: SelfProof) => ({ currentUsername: d.currentUsername.trim(), currentPassword: d.currentPassword });

/** 儲存:設定加上本人確認(測試登入用 ldapRequest,不帶自己的密碼) */
export const ldapSaveRequest = (d: LdapDraft) => ({ ...ldapRequest(d), ...selfProof(d) });
/** 停用:只改開關,一樣要本人確認 */
export const ldapDisableRequest = (d: SelfProof) => ({ config: { enabled: false }, ...selfProof(d) });

/** 本人確認的欄位填齊、剛登入的期限沒過,才讓人按儲存(真正的檢查在後端) */
export function ldapReauthReady(view: Pick<LdapSettingsView, "reauth">, d: SelfProof, now = Date.now()): boolean {
  switch (view.reauth?.method) {
    case "password": return d.currentPassword !== "";
    case "recentLogin": return !!view.reauth.until && now < Date.parse(view.reauth.until);
    default: return false;
  }
}

export function ldapWarnings(c: Pick<LdapConfig, "url" | "startTLS" | "insecureSkipVerify">): string[] {
  const out: string[] = [];
  if (/^\s*ldap:\/\//i.test(c.url) && !c.startTLS) out.push("明文連線(ldap:// 且沒開 StartTLS):使用者密碼會在網路上明碼傳送");
  if (c.insecureSkipVerify) out.push("不驗證伺服器憑證:連線可能被攔截,只建議測試用");
  return out;
}

const normalizeURL = (u: string) => u.trim().replace(/\/+$/, "").toLowerCase();

/** 存的密碼只能用在原本的連線目標:網址、TLS 設定、服務帳號 DN 改了就要重填 */
export function needsBindPassword(view: LdapSettingsView, d: LdapDraft): boolean {
  if (d.method !== "search" || d.bindPassword) return false;
  if (!view.hasBindPassword) return true;
  const was = view.config, now = ldapRequestConfig(d);
  return normalizeURL(was.url) !== normalizeURL(now.url) || was.startTLS !== now.startTLS
    || was.insecureSkipVerify !== now.insecureSkipVerify || was.caCert.trim() !== now.caCert.trim() || was.bindDN.trim() !== now.bindDN.trim();
}

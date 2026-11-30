// 瀏覽器授權(「使用 GitHub / GitLab / Google 登入」;後端 core/modules/integrations/oauth_connect.go)的資料層與純函式。
// Meta 登入(modules/facebook)共用 connectResultText。不依賴 React 與瀏覽器。權杖與 client secret 不會回到畫面。
import type { Call } from "./adapter.ts";
import type { Args } from "./args.ts";
import { ApiError } from "../lib/http.ts";
import { credentialState, type OrgCredential } from "./credentials.ts";
import { attempt } from "./integrationShared.ts";

export type ConnectKind = "github" | "gitlab" | "gcp";
export const CONNECT_PLATFORM: Record<ConnectKind, string> = { github: "GitHub", gitlab: "GitLab", gcp: "Google" };

export type ConnectStatus = { available: boolean; redirectUri: string; pending: boolean };
/** view 裡多出來的欄位(只有組織管理員有) */
export type ConnectView = { login?: ConnectStatus; appCredential?: OrgCredential };

/** 會改資料的名稱(org_connect_start 只拿授權頁網址,畫面接著整頁導走,不列) */
export const CONNECT_WRITES = ["org_connect_finish"];

/** 回呼導回畫面時網址帶的參數(#/settings/repos?github_connect=…) */
export const connectParam = (kind: ConnectKind) => `${kind}_connect`;

/** 只認固定代碼(網址上的其他文字不顯示);ok 與沒有值是 undefined */
export function connectResultText(platform: string, code: string | undefined): string | undefined {
  if (code === "denied") return `${platform} 登入被取消,或 ${platform} 沒有授權。`;
  if (code === "expired") return `${platform} 登入已失效(逾時、重複使用,或不是在同一個瀏覽器開始的),請重新登入。`;
  return undefined;
}

/** 整頁導過去之前確認是該平台的授權頁(GitLab 是組織設定的那一台);不是就丟錯 */
export function authorizeURL(kind: ConnectKind, url: string, gitlabBase?: string): string {
  const prefix = kind === "github" ? "https://github.com/login/oauth/authorize?"
    : kind === "gcp" ? "https://accounts.google.com/o/oauth2/v2/auth?"
      : `${(gitlabBase || "https://gitlab.com").replace(/\/+$/, "")}/oauth/authorize?`;
  if (!prefix.startsWith("https://") || !url.toLowerCase().startsWith(prefix.toLowerCase())) throw new Error("伺服器回傳的授權網址不對");
  return url;
}

/** 應用程式憑證的種類 */
export const appKind = (kind: ConnectKind) => `${kind}_app`;

/** 應用程式憑證的內容(送 org_credential_set 的 serviceAccountJson) */
export function appCredentialJSON(kind: ConnectKind, clientId: string, clientSecret: string, baseUrl = ""): string {
  const base = kind === "gitlab" ? baseUrl.trim() : "";
  return JSON.stringify({ clientId: clientId.trim(), clientSecret: clientSecret.trim(), ...(base ? { baseUrl: base } : {}) });
}

/** 組織管理員的授權狀態與應用程式憑證;不是管理員、讀不到或伺服器沒有這個功能就什麼都不加 */
export async function connectState(call: Call, kind: ConnectKind): Promise<ConnectView> {
  if (!(await call.isAdmin())) return {};
  const login = (await attempt(() => call.get(`/integrations/connect/${kind}`))).data as ConnectStatus | undefined;
  if (typeof login?.available !== "boolean") return {};
  const appCredential = await credentialState(call, appKind(kind)).catch((): OrgCredential => ({ kind: appKind(kind), configured: false }));
  return { login: { available: login.available, redirectUri: String(login.redirectUri ?? ""), pending: login.pending === true }, appCredential };
}

/** 不認得的名稱回 undefined */
export async function connectTool(call: Call, name: string, args: Args): Promise<unknown> {
  if (name !== "org_connect_start" && name !== "org_connect_finish") return undefined;
  const kind = args.kind;
  if (kind !== "github" && kind !== "gitlab" && kind !== "gcp") throw new ApiError("不認得的憑證種類", 400);
  if (name === "org_connect_start") return call.post(`/integrations/connect/${kind}`);
  await call.post(`/integrations/connect/${kind}/finish`);
  return {};
}

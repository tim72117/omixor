// 瀏覽器授權(「使用 GitHub / GitLab / Google 登入」;後端 core/modules/integrations/oauth_connect.go)的資料層與純函式。
// Meta 登入(modules/facebook)共用 connectResultText。不依賴 React 與瀏覽器。權杖與 client secret 不會回到畫面。
import { ApiError } from "../lib/http.ts";
import { changed, client, get, post } from "./client.ts";
import { credentialState, type OrgCredential } from "./credentials.ts";
import { attempt } from "./integrationShared.ts";

export type ConnectKind = "github" | "gitlab" | "gcp";
export const CONNECT_PLATFORM: Record<ConnectKind, string> = { github: "GitHub", gitlab: "GitLab", gcp: "Google" };

export type ConnectStatus = { available: boolean; redirectUri: string; pending: boolean };
/** 各平台的資料多出來的欄位(只有組織管理員有) */
export type ConnectView = { login?: ConnectStatus; appCredential?: OrgCredential };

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

/** 應用程式憑證的內容(setCredential 的 serviceAccountJson) */
export function appCredentialJSON(kind: ConnectKind, clientId: string, clientSecret: string, baseUrl = ""): string {
  const base = kind === "gitlab" ? baseUrl.trim() : "";
  return JSON.stringify({ clientId: clientId.trim(), clientSecret: clientSecret.trim(), ...(base ? { baseUrl: base } : {}) });
}

/** 組織管理員的授權狀態與應用程式憑證;不是管理員、讀不到或伺服器沒有這個功能就什麼都不加 */
export async function connectState(kind: ConnectKind): Promise<ConnectView> {
  if (!(await client().isAdmin())) return {};
  const login = (await attempt(() => get(`/integrations/connect/${kind}`))).data as ConnectStatus | undefined;
  if (typeof login?.available !== "boolean") return {};
  const appCredential = await credentialState(appKind(kind)).catch((): OrgCredential => ({ kind: appKind(kind), configured: false }));
  return { login: { available: login.available, redirectUri: String(login.redirectUri ?? ""), pending: login.pending === true }, appCredential };
}

/** 一個平台的資料加上瀏覽器授權的狀態(組織管理員) */
export async function withConnect<T extends object>(kind: ConnectKind, data: Promise<T>): Promise<T & ConnectView> {
  const [v, connect] = await Promise.all([data, connectState(kind)]);
  return { ...v, ...connect };
}

function checkKind(kind: ConnectKind): ConnectKind {
  if (kind !== "github" && kind !== "gitlab" && kind !== "gcp") throw new ApiError("不認得的憑證種類", 400);
  return kind;
}

/** 只拿授權頁網址(不改資料),畫面接著整頁導過去 */
export const startConnect = async (kind: ConnectKind) => post<{ url: string }>(`/integrations/connect/${checkKind(kind)}`);
/** 授權回來後換權杖、取代目前的憑證 */
export const finishConnect = async (kind: ConnectKind) => {
  await changed(post(`/integrations/connect/${checkKind(kind)}/finish`));
};

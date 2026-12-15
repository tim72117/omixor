// 網頁版登入:omixor server 的 evoleap(server/webauth.go)與 LDAP 帳號密碼(login(),server/webauth_ldap.go)。
import { useEffect, useState } from "react";
import { CSRF_HEADERS } from "../lib/http.ts";
import { nextAuthStatus } from "./authStatus.ts";
import { parseAuthResponse } from "./loginError";
import { setLoginNotice } from "./loginNotice.ts";
import { canCreateOrg } from "./orgRights.ts";
import { setCapabilities, type Capabilities } from "../server/scope";

/** serverAdmin:真正的伺服器管理員;只用來決定畫面顯示「新增組織」 */
export type AuthUser = { id: string; name: string; email?: string; serverAdmin?: boolean };
// denied:有 session 但不能用的原因;unavailable:暫時查不出能不能用(原本已登入的話 loggedIn 保持 true,見 authStatus.ts)
// methods:可用的登入方式;capabilities:有後端的畫面
export type AuthStatus = { methods?: string[]; capabilities?: Capabilities; loggedIn: boolean; user?: AuthUser; denied?: string; unavailable?: string };

let current: AuthStatus | undefined;
const subs = new Set<(s: AuthStatus) => void>();

// 這個分頁看過的登入者
let seenUser = "";

const loginSubs = new Set<(loggedIn: boolean) => void>();

/** 登入狀態從登入變成登出、或登出變成登入時通知(第一次問到的狀態不算) */
export function onLoginChange(f: (loggedIn: boolean) => void): () => void {
  loginSubs.add(f);
  return () => void loginSubs.delete(f);
}

export async function refreshAuth(): Promise<AuthStatus> {
  const r = await fetch("/api/auth/web/status");
  const next = nextAuthStatus(current, (await r.json()) as AuthStatus);
  const id = next.loggedIn ? next.user?.id ?? "" : "";
  // 同一個分頁換了人登入:整頁重新載入,不能沿用上一個人的快取(view 快取、他選的組織)
  if (id && seenUser && id !== seenUser) {
    window.location.reload();
    return next;
  }
  if (id) seenUser = id;
  const was = current?.loggedIn;
  current = next;
  setCapabilities(next.capabilities);
  subs.forEach((f) => f(current!));
  if (was !== undefined && was !== next.loggedIn) loginSubs.forEach((f) => f(next.loggedIn));
  return current;
}

let pending: Promise<unknown> | undefined;

/** 登入狀態(第一次呼叫時去問;api.ts 靠它決定走哪個資料層)。問不到回 undefined,下次再問 */
export async function authReady(): Promise<AuthStatus | undefined> {
  if (!current) await (pending ??= refreshAuth().catch(() => {}).finally(() => (pending = undefined)));
  return current;
}

/** 最後一次問到的登入狀態 */
export const currentAuth = () => current;

export function useAuth(): AuthStatus | undefined {
  const [s, setS] = useState(current);
  useEffect(() => {
    subs.add(setS);
    if (!current) void authReady();
    return () => void subs.delete(setS);
  }, []);
  return s;
}

/** 能不能新增組織(伺服器管理員;只決定顯示,權限在後端) */
export function useCanCreateOrg() {
  return canCreateOrg(useAuth());
}

async function post(path: string, body: unknown) {
  const r = await fetch(path, { method: "POST", headers: { "Content-Type": "application/json", ...CSRF_HEADERS }, body: JSON.stringify(body) });
  return parseAuthResponse(r.status, r.ok, r.headers.get("Retry-After"), await r.text());
}

export async function login(username: string, password: string) {
  await post("/api/auth/web/login", { username, password });
  setLoginNotice("");
  await refreshAuth();
}

export async function logout() {
  await post("/api/auth/web/logout", {});
  await refreshAuth();
}

// 沒登入就顯示登入頁;API 回 401(session 過期)也會回到登入頁
import type { ReactNode } from "react";
import { ErrorText } from "../components/ErrorText";
import { setOrgUser } from "../lib/orgSelection";
import { logout, refreshAuth, useAuth } from "./auth";
import { ServerLogin, useReturnAfterLogin } from "./ServerLogin";
import css from "./auth.module.css";

// 任何 API 回 401 就重新確認登入狀態
const origFetch = window.fetch.bind(window);
window.fetch = async (...args: Parameters<typeof fetch>) => {
  const r = await origFetch(...args);
  const url = String(args[0] instanceof Request ? args[0].url : args[0]);
  if (r.status === 401 && url.includes("/api/") && !url.includes("/api/auth/")) refreshAuth().catch(() => {});
  return r;
};

export function AuthGate({ children }: { children: ReactNode }) {
  const s = useAuth();
  useReturnAfterLogin(!!s?.loggedIn);
  if (!s) return <div className={css.loading}>載入中…</div>;
  if (!s.loggedIn) return s.unavailable ? <Unavailable reason={s.unavailable} /> : <ServerLogin methods={s.methods ?? []} denied={s.denied} />;
  if (s.user) setOrgUser(s.user.id); // 在任何組織資料的請求之前
  // 使用中暫時查不出:只加提示,children 的位置不變(不重新掛載)
  return (
    <>
      {s.unavailable && <UnavailableNotice reason={s.unavailable} />}
      {children}
    </>
  );
}

function UnavailableNotice({ reason }: { reason: string }) {
  return (
    <div className={css.notice} role="status">
      <ErrorText>{reason}</ErrorText>
      <button className="btn small" onClick={() => void refreshAuth().catch(() => {})}>重試</button>
    </div>
  );
}

function Unavailable({ reason }: { reason: string }) {
  return (
    <div className={css.bg}>
      <div className={css.card}>
        <ErrorText>{reason}</ErrorText>
        <button className={"btn primary " + css.center} onClick={() => void refreshAuth()}>重試</button>
        <button className={"btn " + css.center} onClick={() => void logout()}>登出</button>
      </div>
    </div>
  );
}

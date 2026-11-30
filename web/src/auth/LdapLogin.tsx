// 公司帳號(LDAP)的帳號密碼登入表單,放在登入頁的卡片裡(ServerLogin.tsx;伺服器有啟用 LDAP 才顯示)。
// 送到 POST /api/auth/web/login(server/webauth_ldap.go);錯誤訊息的處理見 loginError.ts。登入成功後 AuthGate 直接換成畫面。
import { useState } from "react";
import { ErrorText } from "../components/ErrorText";
import { login } from "./auth";
import css from "./auth.module.css";

export function LdapLogin() {
  const [u, setU] = useState("");
  const [p, setP] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string>();
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr(undefined);
    try {
      await login(u, p);
    } catch (e: any) {
      setErr(e.message);
      setP("");
    } finally {
      setBusy(false);
    }
  };
  return (
    <form className="col gap8" onSubmit={submit}>
      <div className={"muted caption " + css.centerText}>用公司的 LDAP 帳號登入</div>
      <input className="input" placeholder="帳號" autoComplete="username" autoFocus value={u} onChange={(e) => setU(e.target.value)} />
      <input className="input" placeholder="密碼" type="password" autoComplete="current-password" value={p} onChange={(e) => setP(e.target.value)} />
      <ErrorText>{err}</ErrorText>
      <button className={"btn primary " + css.center} disabled={busy || !u.trim() || !p} type="submit">
        {busy ? "登入中…" : "登入"}
      </button>
    </form>
  );
}

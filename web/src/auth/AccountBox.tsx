// 側欄左下角:目前登入的是誰,可以登出。
import { useRun } from "../api";
import { Icon } from "../components/Icon";
import css from "./auth.module.css";
import { logout, useAuth } from "./auth";

export function AccountBox() {
  const auth = useAuth();
  const out = useRun();
  const me = auth?.user;
  if (!me) return null;
  return (
    <div className={css.box}>
      <div className={css.current}>
        <Icon name="person.crop.circle" size={16} />
        <div className={"col grow " + css.currentText}>
          <span className="ellipsis">{me.name}</span>
          <span className="caption muted ellipsis">{me.email ?? ""}</span>
        </div>
      </div>
      {auth?.loggedIn && (
        <button className={css.logout} disabled={out.busy} onClick={() => void out.run(logout)}>
          <Icon name="rectangle.portrait.and.arrow.right" size={13} /> 登出
        </button>
      )}
      {out.error && <div className={"caption " + css.err}>{out.error}</div>}
    </div>
  );
}

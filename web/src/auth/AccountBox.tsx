// 側欄左下角:目前登入的是誰,可以登出。
import { useRun, useView } from "../api";
import { Icon } from "../components/Icon";
import type { Account } from "./account";
import css from "./auth.module.css";
import { logout, useAuth } from "./auth";

export function AccountBox() {
  const [acc] = useView<Account>("account", ["account", "orgs"]);
  const auth = useAuth();
  const out = useRun();
  if (!acc) return null;
  const me = auth?.user;
  return (
    <div className={css.box}>
      <div className={css.current} title={acc.error}>
        <Icon name="person.crop.circle" size={16} />
        <div className={"col grow " + css.currentText}>
          <span className="ellipsis">{me?.name ?? ""}</span>
          <span className="caption muted ellipsis">{me?.email ?? ""}</span>
        </div>
        {acc.error && <span className={css.errDot} />}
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

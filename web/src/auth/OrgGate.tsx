// 還沒有組織時的畫面(不自動建立預設組織;登入成功就能進來,不在連線時擋下):
//   - 伺服器管理員:直接建立第一個組織
//   - 其他人:說明要請管理員處理;組織清單一有內容就自動進入主畫面
// 可以登出。已經有組織時直接顯示主畫面。
import { useState, type ReactNode } from "react";
import { useQuery, useRun } from "../api";
import { createOrg, orgsQuery } from "../server/orgs";
import { ErrorText } from "../components/ErrorText";
import { Icon } from "../components/Icon";
import { usePageTitle } from "../lib/pageTitle";
import { logout, useCanCreateOrg } from "./auth";
import css from "./auth.module.css";

export function OrgGate({ children }: { children: ReactNode }) {
  const { data: idx } = useQuery(orgsQuery);
  if (!idx || idx.orgs.length > 0) return <>{children}</>;
  return <NoOrgs />;
}

function NoOrgs() {
  const { busy, error, run } = useRun();
  const [name, setName] = useState("");
  const admin = useCanCreateOrg(); // 伺服器管理員(其他人看說明)
  usePageTitle("沒有組織 · omixor");
  const create = () =>
    run(async () => {
      await createOrg({ name: name.trim(), symbol: "building.2", color: "blue" });
    });
  return (
    <div className={css.bg}>
      <div className={css.card + " " + css.wideCard}>
        <div className={"row gap8 " + css.center}>
          <Icon name="building.2" size={22} />
          <span className="h2">還沒有組織</span>
        </div>
        {admin ? (
          <>
            <div className="caption">資料庫裡還沒有任何組織。建立第一個組織後就會進入主畫面,之後可以在「設定 › 組織」改名稱、圖示或新增其他組織。</div>
            <input className="input" placeholder="組織名稱(例如 我的團隊)" value={name} autoFocus
              onChange={(e) => setName(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter" && !e.nativeEvent.isComposing && name.trim() && !busy) void create(); }} />
            <button className="btn primary" disabled={!name.trim() || busy} onClick={() => void create()}>
              {busy ? "建立中…" : "建立組織"}
            </button>
          </>
        ) : (
          <div className="caption">你的帳號還沒有加入任何組織。請組織管理員把你加進去,或請伺服器管理員建立組織;加入後這個畫面會自動進入主畫面(沒有的話請重新整理)。</div>
        )}
        <ErrorText>{error}</ErrorText>
        <div className={"row gap8 " + css.center}>
          <button className="btn link" disabled={busy} onClick={() => void run(logout)}>登出</button>
        </div>
      </div>
    </div>
  );
}

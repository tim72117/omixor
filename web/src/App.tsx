import { Suspense, useEffect, useRef, useState } from "react";
import { useView } from "./api";
import { AccountBox } from "./auth/AccountBox";
import s from "./App.module.css";
import { EmptyState } from "./components/EmptyState";
import { Icon } from "./components/Icon";
import { IconButton } from "./components/IconButton";
import { Dropdown, MenuList } from "./components/Menu";
import { color } from "./lib/color";
import { switchOrg, usePinSelectedOrg } from "./lib/switchOrg";
import { clearFocus, go, goBack, guardedNavigate, routeStore, useNavSync } from "./lib/nav";
import { DirectoryProvider } from "./lib/directory";
import { useFeatures, useFeaturesError, useFeaturesSync, useLocalNotice, useTimedNotice } from "./features";
import { PluginToolbar } from "./modules/PluginToolbar";
import { SECTION_VIEWS } from "./sections";
import { HOME_SECTION, SECTIONS, type Nav, type SectionId } from "./types";
import type { OrgIndex } from "./models";
import { StatusDot } from "./components/StatusDot";

/** 側邊欄徽章:各功能可以登記 view「badges」回傳 {section: 數字} */
function useBadges(): Record<string, number> {
  const [b] = useView<Record<string, number>>("badges", ["alerts", "incidents", "approvals", "issues", "agents", "pipeline_runs", "voice_jobs"], { throttleMs: 5000 });
  return b ?? {};
}

export function App() {
  const [nav] = useView<Nav>("nav");
  const badges = useBadges();
  useFeaturesSync();
  const flags = useFeatures();
  // 這個分頁的所在頁以網址為準(lib/nav.ts);網址沒有路由時 useNavSync 會採用後端的目前頁
  const { route, canGoBack } = useNavSync(nav);
  // 系統設定關掉的頁面不顯示(useNavSync 會把網址換成預設落點;這裡先照預設落點畫,不閃一下)
  const asked = (route?.section ?? HOME_SECTION) as SectionId;
  const available = (id: SectionId) => flags.visible(id);
  const wanted: SectionId = SECTION_VIEWS[asked] && available(asked) ? asked : HOME_SECTION;
  // 這個組織用不了的頁面:改到能用的頁面,網址一起換
  const section: SectionId = available(wanted) ? wanted : (SECTIONS.find((x) => available(x.id))?.id ?? "settings");
  // 只有部分頁面有後端:網址指到沒有的頁面就換掉
  const unavailable = !flags.loading && !!route && !available(asked) && available(section);
  useEffect(() => { if (unavailable) routeStore.redirect(section); }, [unavailable, section]);
  const View = SECTION_VIEWS[section];
  return (
    <DirectoryProvider>
    <div className="app">
      <aside className="sidebar">
        <OrgSwitcher />
        {(["main", "auto", "end"] as const).filter((g) => SECTIONS.some((s) => s.group === g && available(s.id))).map((g) => (
          <div key={g} className="side-group">
            {g === "main" && <div className="side-label">維運</div>}
            {g === "auto" && <div className="side-label">自動化</div>}
            {SECTIONS.filter((s) => s.group === g && available(s.id)).map((s) => (
              <button key={s.id} className={"side-item" + (s.id === section ? " on" : "")} onClick={() => go(s.id)}>
                <Icon name={s.icon} size={15} />
                <span>{s.title}</span>
                {badges[s.id] ? <span className="side-badge">{badges[s.id]}</span> : null}
              </button>
            ))}
          </div>
        ))}
        <div className={s.spacer} />
        <AccountBox />
        <McpStatus />
      </aside>
      <main className="main">
        <header className={"toolbar " + s.toolbar}>
          {canGoBack && <button className={"btn link " + s.back} title="回到上一個畫面" onClick={goBack}><Icon name="chevron.left" size={14} />返回</button>}
          <div className={"row gap4 " + s.toolbarRight}>
            <PluginToolbar />
          </div>
        </header>
        <FeaturesLoadError />
        <FeatureNotice />
        <div className="content">
          <Suspense fallback={<div className={"muted " + s.loading}>載入中…</div>}>
            {!available(section)
              ? <EmptyState title="沒有可以顯示的頁面" icon="switch.2" message="這個組織關閉了開發進度;其他頁面這台伺服器還沒提供。" />
              : <View key={section} focusId={route?.focusId} clearFocus={clearFocus} />}
          </Suspense>
        </div>
      </main>
    </div>
    </DirectoryProvider>
  );
}

/** 讀不到功能開關(view「system」)時一直顯示:讀到過就照最後一份,從來沒讀到就用保守預設(實驗功能關) */
function FeaturesLoadError() {
  const err = useFeaturesError();
  const flags = useFeatures();
  if (!err) return null;
  return (
    <div className={"feature-notice c-warn"}>
      <Icon name="exclamationmark.triangle" size={14} />
      <span>讀不到功能開關:{err}。{flags.view ? "目前照最後一次讀到的設定顯示。" : "目前用保守預設(實驗功能關)。"}</span>
    </div>
  );
}

/** 跳到關掉的功能、所在頁被關掉時,畫面上方的提示(5 秒後自動消失;同 App 的 FeatureNoticeBanner) */
function FeatureNotice() {
  const flags = useFeatures();
  const server = flags.view?.notice;
  // 第一次讀到時已經有的提示是之前的,不顯示
  const base = useRef<number>();
  if (server && base.current === undefined) base.current = server.seq;
  const fresh = server && base.current !== undefined && server.seq > base.current ? server : undefined;
  const [s, closeS] = useTimedNotice(fresh?.seq ?? 0, fresh?.text ?? "");
  const local = useLocalNotice();
  const [l, closeL] = useTimedNotice(local.seq, local.text);
  const text = l ?? s;
  if (!text) return null;
  const close = () => { closeS(); closeL(); };
  return (
    <div className="feature-notice">
      <Icon name="switch.2" size={14} />
      <span>{text}</span>
      <button className="btn link" onClick={() => { close(); void guardedNavigate("settings", "features"); }}>前往 設定 › 功能</button>
      <IconButton icon="xmark" size={12} title="關閉" onClick={close} />
    </div>
  );
}

function OrgSwitcher() {
  const [idx] = useView<OrgIndex>("orgs");
  const [open, setOpen] = useState(false);
  const cur = idx?.orgs.find((o) => o.id === idx.current);
  usePinSelectedOrg(idx);
  return (
    <div className="org-switcher">
      <button className="org-current" onClick={() => setOpen(!open)}>
        <Icon name={cur?.symbol ?? "building.2"} size={15} color={color(cur?.color)} />
        <span>{cur?.name ?? "…"}</span>
        <Icon name="chevron.down" size={12} className="muted" />
      </button>
      {open && (
        <Dropdown className={s.orgMenu} onMouseLeave={() => setOpen(false)}>
          <MenuList checkColumn={false} close={() => setOpen(false)} items={(idx?.orgs ?? []).map((o) => ({
            label: <><Icon name={o.symbol} size={14} color={color(o.color)} /> {o.name} {o.id === idx?.current && <span className="muted">✓</span>}</>,
            onClick: () => { if (o.id !== idx?.current) switchOrg(o.id); },
          }))} />
        </Dropdown>
      )}
    </div>
  );
}

// MCP 的位址與用法在 設定 › 整合;側欄只在這個部署沒有 MCP 入口時提醒,按了跳過去看原因
function McpStatus() {
  const [m] = useView<{ status: { state: string; error?: string }; url: string }>("mcp");
  if (!m || m.status.state === "listening") return null;
  return (
    <button className="btn link mcp-status" title={m.status.error ?? m.status.state} onClick={() => go("settings", "integrations")}>
      <StatusDot c="orange" size={7} />
      <span className="caption">沒有 MCP 入口</span>
    </button>
  );
}

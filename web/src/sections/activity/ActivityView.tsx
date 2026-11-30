// 動態:誰在什麼時候做了什麼(伺服器從操作紀錄組出,只列看得到的)。寫自由訊息是 MCP 工具 activity_post,畫面只讀。
import { useEffect, useState } from "react";
import { useActionQuery } from "../../api";
import { EmptyState } from "../../components/EmptyState";
import { Icon } from "../../components/Icon";
import { PageHeader } from "../../components/PageHeader";
import { ViewState } from "../../components/ViewState";
import { useCanGo } from "../../features";
import { dateTime, relative } from "../../lib/format";
import { go } from "../../lib/nav";
import { SECTIONS, type ActorView, type SectionId } from "../../types";
import type { SectionProps } from "../index";
import css from "./activity.module.css";

export type ActivityItem = {
  id: number; at: string; actor?: ActorView; action: string;
  section: string; icon: string; text: string; ref?: string;
};
type ActivityPage = { items: ActivityItem[]; next?: number };

const PAGE = 50;

export default function ActivityView({ focusId, clearFocus }: SectionProps) {
  // 往舊翻:記住每一頁的起點(看到的永遠是一頁,重讀時照現在的權限,不把舊內容疊在記憶體裡)
  const [cursors, setCursors] = useState<number[]>([]);
  const before = cursors[cursors.length - 1] ?? 0;
  const page = useActionQuery<ActivityPage>("activity_history", before ? { before, limit: PAGE } : { limit: PAGE }, ["activity"]);
  const next = page.data?.next;
  useEffect(() => { if (focusId) clearFocus(); }, [focusId, clearFocus]);

  return (
    <div className="col gap12">
      <PageHeader title="動態" subtitle="組織裡最近發生的事" />
      <ViewState view={page} what="動態">
        {({ items }) => items.length === 0
          ? <EmptyState title={next ? "這一頁沒有看得到的動態" : "還沒有動態"} icon="clock.arrow.circlepath" />
          : <ul className={css.list}>{items.map((i) => <Row key={i.id} item={i} />)}</ul>}
      </ViewState>
      <div className="row gap8">
        {cursors.length > 0 && <button className="btn small" onClick={() => setCursors(cursors.slice(0, -1))}>較新</button>}
        {next ? <button className="btn small" onClick={() => setCursors([...cursors, next])}>較舊</button> : null}
      </div>
    </div>
  );
}

function Row({ item }: { item: ActivityItem }) {
  const canGo = useCanGo();
  const section = SECTIONS.find((x) => x.id === item.section);
  const target = item.ref && section && canGo(section.id) ? (section.id as SectionId) : undefined;
  const who = item.actor?.name || item.actor?.handle || "系統";
  return (
    <li className={css.row}>
      <Icon name={item.icon} size={15} className="muted" />
      <div className={"col gap4 " + css.body}>
        <div className={css.text}>{item.text}</div>
        <div className="caption muted">
          {who}{item.actor?.kind === "agent" ? "(AI)" : ""}
          {section ? ` · ${section.title}` : ""}
          {" · "}<span title={dateTime(item.at)}>{relative(item.at)}</span>
        </div>
      </div>
      {target && <button className="btn link" onClick={() => void go(target, item.ref)}>查看</button>}
    </li>
  );
}

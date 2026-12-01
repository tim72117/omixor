// ⌘K 指令面板:跳到頁面、事件(Swift 的 CommandPalette;服務、伺服器、自動化流程的項目在同目錄的 paletteEntries.ts)。
// 網頁版沒有開放它,和其他範例畫面一起放在 samples/
import { useEffect, useRef, useState } from "react";
import { useView } from "../sampleStubs";
import { Icon } from "../../components/Icon";
import { go } from "../../lib/nav";
import { arr, type Incident } from "../../models";
import css from "./CommandPalette.module.css";
import { useFeatures } from "../../features";
import { SECTIONS, type SectionId } from "../../types";
import { Modal } from "../../components/Modal";

// feature:這個項目所在的分頁(系統設定關掉的不列;所屬頁面關了也不列)
export type Entry = { id: string; title: string; detail: string; icon: string; section: SectionId; focus?: string; feature?: string };

export function CommandPalette({ onClose }: { onClose: () => void }) {
  const [incidents] = useView<Incident[]>("incidents");
  const [query, setQuery] = useState("");
  const [sel, setSel] = useState(0);
  const listRef = useRef<HTMLDivElement>(null);
  const flags = useFeatures();
  const all: Entry[] = ([
    ...SECTIONS.map((s) => ({ id: `s-${s.id}`, title: s.title, detail: "頁面", icon: s.icon, section: s.id })),
    ...arr<Incident>(incidents).map((i) => ({ id: `inc-${i.id}`, title: `${i.id} ${i.title}`, detail: "事件", icon: "flame", section: "incidents" as SectionId, focus: i.id, feature: "incidents.list" })),
  ] as Entry[]).filter((e) => flags.visible(e.section) && (!e.feature || flags.enabled(e.feature)));
  const q = query.trim().toLowerCase();
  const entries = (q ? all.filter((e) => e.title.toLowerCase().includes(q) || e.detail.toLowerCase().includes(q)) : all).slice(0, 40);
  useEffect(() => setSel(0), [query]);
  useEffect(() => { listRef.current?.querySelector("." + css.on)?.scrollIntoView({ block: "nearest" }); }, [sel]);
  const run = (e?: Entry) => { if (!e) return; go(e.section, e.focus); onClose(); };
  return (
    <Modal open onClose={onClose} width={560} height={420} className={css.palette} ariaLabel="指令面板" onKeyDown={(e) => {
        if (e.key === "ArrowDown") { e.preventDefault(); setSel((s) => Math.min(entries.length - 1, s + 1)); }
        else if (e.key === "ArrowUp") { e.preventDefault(); setSel((s) => Math.max(0, s - 1)); }
        else if (e.key === "Enter" && !e.nativeEvent.isComposing) run(entries[sel]);
      }}>
        <div className={css.input}>
          <Icon name="magnifyingglass" size={16} className="muted" />
          <input autoFocus value={query} placeholder="搜尋頁面、事件…" onChange={(e) => setQuery(e.target.value)} />
        </div>
        <div className={css.list} ref={listRef}>
          {entries.map((e, i) => (
            <button key={e.id} className={css.item + (i === sel ? " " + css.on : "")} onMouseEnter={() => setSel(i)} onClick={() => run(e)}>
              <span className={css.icon}><Icon name={e.icon} size={14} /></span>
              <span className="grow ellipsis">{e.title}</span>
              <span className="caption muted">{e.detail}</span>
            </button>
          ))}
          {entries.length === 0 && <div className={"muted " + css.empty}>找不到符合的項目</div>}
        </div>
    </Modal>
  );
}

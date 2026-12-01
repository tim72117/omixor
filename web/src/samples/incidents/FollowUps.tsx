// 事件的後續工作(原本在 sections/incidents/IncDetail.tsx):詳情的「後續工作」卡、檢討報告的「建立工作項目」。
// 工作項目是範例資料(view work_items、tool work_item_create,見 ../mcp/README.md)。復原方式見 ../README.md。
import { useState } from "react";
import { useRun } from "../../api";
import { useView, tool } from "../sampleStubs";
import { AIBadge } from "../../components/Badge";
import { Card } from "../../components/Card";
import { ErrorText } from "../../components/ErrorText";
import { Icon } from "../../components/Icon";
import { rowButtonClass } from "../../components/RowButton";
import { canGo } from "../../features";
import { useDirectory } from "../../lib/directory";
import { go } from "../../lib/nav";
import { WORK_STATUS_LABEL, arr, type Incident, type WorkItem } from "../../models";
import css from "../../sections/incidents/incidents.module.css";

export const useWorkItems = (): WorkItem[] => arr<WorkItem>(useView<WorkItem[]>("work_items")[0]);

export function FollowUps({ inc }: { inc: Incident }) {
  const workItems = useWorkItems();
  const dir = useDirectory();
  const [adding, setAdding] = useState(false);
  const [title, setTitle] = useState("");
  const { busy, error, run } = useRun();
  const items = inc.followUps.map((id) => workItems.find((w) => w.id === id)).filter((w): w is NonNullable<typeof w> => !!w);
  const add = () => run(async () => {
    const tt = title.trim();
    if (!tt) return;
    await tool("work_item_create", { title: tt, type: "incident", status: "todo", incident_id: inc.id, points: 2, ...(dir.assignable ? { assignee: dir.assignable } : {}), ...(inc.services[0] ? { service: inc.services[0] } : {}) });
    setTitle(""); setAdding(false);
  });
  return (
    <Card title="後續工作" subtitle={items.length ? `${items.filter((w) => w.status === "done").length}/${items.length} 完成` : undefined}>
      <div className="col gap4">
        {items.length === 0 && !adding && <span className="muted">還沒有後續工作</span>}
        {items.map((w) => (
          <button key={w.id} className={rowButtonClass} title={`到「開發進度」查看 ${w.id}`} onClick={canGo("development") ? () => go("development", w.id) : undefined}>
            <Icon name={w.status === "done" ? "checkmark.circle.fill" : "circle"} size={13} color={w.status === "done" ? "var(--green)" : "var(--fg2)"} />
            <span className={"col grow " + css.gap1}>
              <span className={w.status === "done" ? css.done : undefined}>{w.title}</span>
              <span className="caption muted"><span className="mono">{w.id}</span> · {WORK_STATUS_LABEL[w.status]}{w.assignee ? ` · ${dir.name(w.assignee)}` : ""}</span>
            </span>
            {w.createdByAI && <AIBadge />}
          </button>
        ))}
        {adding ? (
          <div className="row gap6">
            <input className="input grow" autoFocus placeholder="工作標題" value={title} onChange={(e) => setTitle(e.target.value)} onKeyDown={(e) => e.key === "Enter" && !e.nativeEvent.isComposing && add()} />
            <button className="btn small" disabled={!title.trim() || busy} onClick={add}>新增</button>
            <button className="btn small" onClick={() => { setAdding(false); setTitle(""); }}>取消</button>
          </div>
        ) : <button className={"btn link " + css.addLink} onClick={() => setAdding(true)}><Icon name="plus" size={12} />新增後續工作</button>}
        <ErrorText>{error}</ErrorText>
      </div>
    </Card>
  );
}

/** 檢討報告行動項目旁的按鈕(建立過就停用) */
export function CreateWorkItemButton({ inc, title }: { inc: Incident; title: string }) {
  const [created, setCreated] = useState(false);
  const { error, run } = useRun();
  const create = () => run(async () => {
    await tool("work_item_create", { title, type: "incident", status: "todo", incident_id: inc.id, points: 3, ...(inc.services[0] ? { service: inc.services[0] } : {}) });
    setCreated(true);
  });
  return (
    <>
      <button className="btn small" disabled={created} onClick={create}>建立工作項目</button>
      <ErrorText>{error}</ErrorText>
    </>
  );
}

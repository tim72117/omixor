// AI 自動化 › 虛擬角色:角色設定、例行任務、指派任務、看任務進度(Swift 的 AutoAgentsView)
import { AutoTextarea } from "../../components/AutoTextarea";
import { Fragment, useEffect, useState } from "react";
import { ApiError, useQuery, useRun } from "../../api";
import { agentPrompt, cancelTask, createTask, deleteAgent, requeueTask, runRoutine, saveAgent } from "../../server/agents";
import { cabinetQuery } from "../../server/cabinet";
import { issuesQuery } from "../../server/issues";
import { AgentAvatar } from "../../components/Avatar";
import { Card } from "../../components/Card";
import { EmptyState } from "../../components/EmptyState";
import { ErrorText } from "../../components/ErrorText";
import { Icon } from "../../components/Icon";
import { iconButtonClass } from "../../components/IconButton";
import { Markdown } from "../../components/Markdown";
import { Modal, ModalTitle } from "../../components/Modal";
import { Pill } from "../../components/Pill";
import { useCopied } from "../../lib/clipboard";
import { color } from "../../lib/color";
import { useDirectory } from "../../lib/directory";
import { go, type SetMode } from "../../lib/nav";
import {
  DOC_ACCESS_LABEL, PRIORITIES, canManageAgents, PRIORITY_COLOR, PRIORITY_LABEL, ROUTINE_KIND_LABEL, TASK_COLOR, TASK_ICON, TASK_LABEL, leaseLabel, tabTitle, taskOpen,
  type Agent, type AgentRoutine, type AgentTask, type AgentTaskStatus, type CabinetSection, type DocAccess, type Priority, type RoutineKind,
} from "../../models";
import { relative } from "../../lib/format";
import { useIssueLabel, useIsIssueRef } from "../development/issueApi";
import { issueKey } from "../development/issueModel";
import { TransferTasksModal } from "./TransferTasks";
import css from "./automation.module.css";
import { IntInput } from "../../components/IntInput";
import { routineForSave, routineTimeReady } from "./routineModel.ts";
import { agentConflict, agentDraft, conflictText, rebaseAgentDraft, rebasedText } from "./agentModel.ts";
import { useAuto } from "./autoShared";
import { canGo } from "../../features";
import { disclosureClass } from "../../components/Disclosure";
import { fieldClass } from "../../components/Field";
import { rowButtonClass } from "../../components/RowButton";

const PALETTE = ["blue", "teal", "green", "orange", "pink", "purple", "indigo", "gray"];
const SYMBOLS = ["person.crop.circle", "chart.line.uptrend.xyaxis", "waveform", "tray.full", "magnifyingglass", "wrench.and.screwdriver", "shield.lefthalf.filled", "doc.text", "megaphone", "brain.head.profile"];
const WEEKDAYS = ["日", "一", "二", "三", "四", "五", "六"];
const p2 = (n: number) => String(n).padStart(2, "0");

export function scheduleLabel(r: AgentRoutine): string {
  const tt = `${p2(r.hour)}:${p2(r.minute)}`;
  if (r.kind === "daily") return `每天 ${tt}`;
  if (r.kind === "weekly") return `每週${WEEKDAYS[Math.max(1, Math.min(7, r.weekday)) - 1]} ${tt}`;
  return `每 ${r.everyHours} 小時`;
}
/** 上次排程(沒有就從建立時間)之後的下一個時間點 */
export function nextRun(r: AgentRoutine): Date {
  const base = new Date(r.lastRunAt ?? r.createdAt ?? Date.now());
  if (r.kind === "hourly") return new Date(base.getTime() + Math.max(1, r.everyHours) * 3600000);
  const d = new Date(base);
  d.setHours(r.hour, r.minute, 0, 0);
  if (r.kind === "daily") { if (d <= base) d.setDate(d.getDate() + 1); return d; }
  while (d.getDay() !== r.weekday - 1 || d <= base) d.setDate(d.getDate() + 1);
  return d;
}
const fmtMDHM = (d: Date | string) => { const x = new Date(d); return `${x.getMonth() + 1}月${x.getDate()}日 ${p2(x.getHours())}:${p2(x.getMinutes())}`; };

const newRoutine = (): AgentRoutine => ({ id: crypto.randomUUID().toUpperCase(), title: "", instructions: "", kind: "daily", hour: 9, minute: 0, weekday: 2, everyHours: 6, priority: "normal", enabled: true, createdAt: new Date().toISOString() });
const blankAgent = (): Agent => ({ id: "", name: "", role: "", symbol: "person.crop.circle", color: "blue", instructions: "", active: true, routines: [], docAccess: {} });

export function AutoAgents({ selection, setSelection }: { selection?: string; setSelection: (id?: string, mode?: SetMode) => void }) {
  const d = useAuto();
  const [editing, setEditing] = useState<Agent>();
  const manage = canManageAgents(d.agents); // omixor server:只有組織管理員能改角色(核心判斷)
  const agents = d.agents?.agents ?? [];
  useEffect(() => {
    if ((!selection || !agents.some((a) => a.id === selection)) && agents.length) setSelection(agents[0].id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [agents.map((a) => a.id).join(",")]);
  if (!d.agents) {
    return d.agentsError ? <EmptyState title="讀不到虛擬角色" icon="exclamationmark.triangle" message={d.agentsError} /> : <div className={"muted " + css.loading}>載入中…</div>;
  }
  const sel = agents.find((a) => a.id === selection);
  return (
    <div className="split">
      <div className={"split-list " + css.agentList}>
        <div className={"grow " + css.scrollY}>
          {agents.map((a) => {
            const open = d.agents!.tasks.filter((x) => x.agentId === a.id && taskOpen(x.status));
            return (
              <div key={a.id} className={css.listRow + " " + css.agentRow + (selection === a.id ? " " + css.on : "") + (a.active ? "" : " " + css.inactive)} onClick={() => setSelection(a.id, "push")}>
                <AgentAvatar agent={a} size={28} />
                <div className="col grow"><span className="ellipsis">{a.name}</span><span className="caption muted ellipsis">{a.role}</span></div>
                {open.some((x) => x.status === "blocked") && <Icon name="hand.raised.fill" size={12} color="var(--orange)" />}
                {open.length > 0 && <span className="caption muted num">{open.length}</span>}
              </div>
            );
          })}
        </div>
        {manage && <div className={css.listFoot}>
          <button className="btn link" onClick={() => setEditing(blankAgent())}><Icon name="plus" size={12} />新增角色</button>
        </div>}
      </div>
      <div className="split-detail">
        {sel ? <AgentDetail key={sel.id} agent={sel} tasks={d.agents.tasks.filter((x) => x.agentId === sel.id)} edit={() => setEditing(sel)} />
          : <EmptyState title="選一個角色" icon="person.2" message="每個角色有自己的角色設定與例行任務。任務指派後,在 Claude Code 請 AI 以角色身分透過 MCP 領取並回報。" />}
      </div>
      {editing && <EditSheet original={editing} onClose={() => setEditing(undefined)} onSaved={(id) => id && setSelection(id)} />}
    </div>
  );
}

function AgentDetail({ agent, tasks, edit }: { agent: Agent; tasks: AgentTask[]; edit: () => void }) {
  const manage = canManageAgents(useAuto().agents);
  const { data: cab } = useQuery(cabinetQuery);
  const issueLabel = useIssueLabel(), isIssueRef = useIsIssueRef();
  const dir = useDirectory();
  const [title, setTitle] = useState("");
  const [instructions, setInstructions] = useState("");
  const [priority, setPriority] = useState<Priority>("normal");
  const [issue, setIssue] = useState(""); // 選填:連到的 Issue(key);任務會出現在那張 Issue 的卡片上
  const { data: issues } = useQuery(issuesQuery);
  const openIssues = (Array.isArray(issues) ? issues : []).filter((i) => i.status === "open");
  const [selectedTask, setSelectedTask] = useState<string>();
  const [transferring, setTransferring] = useState(false);
  const allAgents = useAuto().agents?.agents ?? [];
  const taskCounts = tasks.reduce<Partial<Record<AgentTaskStatus, number>>>((m, x) => ({ ...m, [x.status]: (m[x.status] ?? 0) + 1 }), {});
  const [copied, copy] = useCopied();
  const { busy, error, run } = useRun();
  const layout = Array.isArray(cab?.layout) ? cab!.layout : [];
  const sorted = [...tasks].sort((a, b) => (taskOpen(a.status) ? 0 : 1) - (taskOpen(b.status) ? 0 : 1) || b.updatedAt.localeCompare(a.updatedAt));
  const copyPrompt = (key: string, task?: string) => run(async () => {
    copy(key, await agentPrompt(agent.id, task));
  });
  const assign = () => run(async () => {
    const r = await createTask({ agentId: agent.id, title: title.trim(), instructions, priority, ...(issue ? { issue } : {}) });
    const id = r?.id;
    if (id) setSelectedTask(id);
    setTitle(""); setInstructions(""); setPriority("normal"); setIssue("");
  });
  const scope = Object.entries(agent.docAccess ?? {}).sort(([a], [b]) => a.localeCompare(b)).flatMap(([k, v]) => {
    const s = layout.find((x) => x.id === k || x.label === k);
    if (s) return [[s.label, v] as [string, DocAccess]];
    for (const sec of layout) {
      const t = sec.tabs.find((x) => x.path === k);
      if (t) return [[`${sec.label} › ${tabTitle(t)}`, v] as [string, DocAccess]];
    }
    return [];
  });
  return (
    <div className={"page-inner " + css.w900}>
      {/* 標題欄至少保留 220px;按鈕群不換字、放不下時整組換到下一行,避免標題被擠成一字一行 */}
      <div className="row gap12 wrap">
        <div className={"row gap12 " + css.headMain}>
          <span className={css.avatarBox}><AgentAvatar agent={agent} size={44} /></span>
          <div className="col grow">
            <span className={"row gap8 " + css.shrink}><span className="page-title ellipsis" title={agent.name}>{agent.name}</span><span className={"mono caption muted ellipsis " + css.shrink2}>{agent.id}</span>{!agent.active && <Pill text="停用" color="gray" />}</span>
            <span className={"muted " + css.anywhere}>{agent.role}</span>
          </div>
        </div>
        <div className="actions">
        <button className="btn" title="複製一段話,貼到 Claude Code 就會以這個角色領取所有待領取任務" onClick={() => copyPrompt("all")}>
          <Icon name="doc.on.clipboard" size={12} />{copied === "all" ? "已複製" : "複製給 Claude Code"}
        </button>
        {manage && <button className="btn" disabled={tasks.length === 0} title={tasks.length === 0 ? "這個角色名下沒有任務" : "把名下的任務轉給另一個角色(不刪角色)"} onClick={() => setTransferring(true)}>轉移任務…</button>}
        {manage && <button className="btn" onClick={edit}>編輯…</button>}
        </div>
      </div>
      {transferring && <TransferTasksModal mode="transfer" from={agent} agents={allAgents} counts={taskCounts} onClose={() => setTransferring(false)} onDone={() => setTransferring(false)} />}
      <ErrorText>{error}</ErrorText>
      <Card title="角色設定" subtitle="AI 領取任務時會一起拿到這段">
        {agent.instructions ? <Markdown text={agent.instructions} /> : <span className="muted">還沒寫角色設定</span>}
      </Card>
      <Card title="例行任務" subtitle="到時間 omixor 會替角色排一筆任務;上一筆沒做完不會重複排">
        {agent.routines.length === 0 && <span className="muted">{manage ? "沒有例行任務,按「編輯…」新增" : "沒有例行任務"}</span>}
        {agent.routines.map((r) => (
          <div key={r.id} className="row gap8">
            <Icon name="clock.arrow.circlepath" size={14} color={r.enabled ? "var(--blue)" : "var(--fg2)"} />
            <div className="col grow"><span>{r.title}</span><span className="caption muted">{scheduleLabel(r)}{r.enabled ? ` · 下次 ${fmtMDHM(nextRun(r))}` : " · 已停用"}</span></div>
            {manage && <button className="btn link" disabled={busy} onClick={() => run(() => runRoutine(agent.id, r.id))}>現在排一筆</button>}
          </div>
        ))}
      </Card>
      <Card title="文件櫃存取範圍" subtitle={manage ? "按「編輯…」調整" : undefined}>
        {scope.length === 0 ? <span className="muted">不能存取文件櫃</span> : (
          <div className="col gap6">
            {scope.map(([label, acc]) => (
              <span key={label} className="row gap6">
                <Icon name={acc === "write" ? "pencil.circle" : acc === "read" ? "eye.circle" : "nosign"} size={13} color={acc === "write" ? "var(--blue)" : "var(--fg2)"} />
                {label}<span className="caption muted">{DOC_ACCESS_LABEL[acc]}</span>
              </span>
            ))}
          </div>
        )}
      </Card>
      <Card title="指派任務">
        <div className="row gap8">
          <input className="input grow" value={title} placeholder={`要${agent.name}做什麼?`} onChange={(e) => setTitle(e.target.value)} />
          <select className={"select " + css.minW100} value={priority} onChange={(e) => setPriority(e.target.value as Priority)}>{PRIORITIES.map((p) => <option key={p} value={p}>{PRIORITY_LABEL[p]}</option>)}</select>
        </div>
        <AutoTextarea ariaLabel="補充說明" value={instructions} placeholder="補充說明(選填,Markdown)" onChange={setInstructions} />
        <div className="row gap8">
          <select className={"select grow"} value={issue} title="連到一張 Issue:任務會顯示在那張 Issue 的卡片上(選填)" onChange={(e) => setIssue(e.target.value)}>
            <option value="">不連 Issue</option>
            {openIssues.map((i) => <option key={i.id} value={issueKey(i)}>{issueKey(i)} {i.title}</option>)}
          </select>
          <button className="btn primary" disabled={!title.trim() || busy} onClick={assign}>指派</button>
        </div>
      </Card>
      <Card title="任務" subtitle={tasks.length ? `${tasks.filter((x) => taskOpen(x.status)).length} 件未完成` : undefined}>
        {tasks.length === 0 && <span className="muted">還沒有任務</span>}
        {sorted.map((tk) => (
          <div key={tk.id} className={"col gap8 " + css.taskItem}>
            <button className={rowButtonClass} onClick={() => setSelectedTask(selectedTask === tk.id ? undefined : tk.id)}>
              <Icon name={TASK_ICON[tk.status]} size={13} color={color(TASK_COLOR[tk.status])} />
              <span className="mono caption muted">{tk.id}</span>
              <span className={"ellipsis grow" + (taskOpen(tk.status) ? "" : " muted")}>{tk.title}</span>
              {leaseLabel(tk) && <span className="caption muted" title="領取租約:鎖定期間不能被其他人領取">{leaseLabel(tk)}</span>}
              {tk.routineId && <Icon name="clock.arrow.circlepath" size={11} className="muted" />}
              {(tk.priority === "urgent" || tk.priority === "high") && <Pill text={PRIORITY_LABEL[tk.priority]} color={PRIORITY_COLOR[tk.priority]} />}
              <Pill text={TASK_LABEL[tk.status]} color={TASK_COLOR[tk.status]} />
              <span className="caption muted">{relative(tk.updatedAt)}</span>
            </button>
            {selectedTask === tk.id && (
              <div className={"col gap8 " + css.indent}>
                <span className="caption muted">{dir.authorName(tk.createdBy)} 建立 · {fmtMDHM(tk.createdAt)}</span>
                {tk.instructions && <Markdown text={tk.instructions} />}
                {(tk.notes ?? []).map((n) => (
                  <span key={n.id} className={"row gap6 " + css.baseline}>
                    <span className={"caption " + css.strong}>{dir.authorName(n.author)}</span>
                    <span className="caption muted">{p2(new Date(n.at).getHours())}:{p2(new Date(n.at).getMinutes())}</span>
                    <span className={css.selectable}>{n.text}</span>
                  </span>
                ))}
                {tk.result && (
                  <div className={"col gap4 " + css.resultBox}>
                    <span className={"row gap4 caption " + css.resultHead}><Icon name="checkmark.seal" size={12} />結果</span>
                    <Markdown text={tk.result} />
                  </div>
                )}
                {(tk.links ?? []).length > 0 && (
                  <div className="row gap8 wrap">
                    {tk.links.map((l) => isIssueRef(l) ? <button key={l} className="btn link" onClick={canGo("development") ? () => go("development", l) : undefined}>{issueLabel(l)}</button> : <span key={l} className={"caption " + css.selectable}>{l}</span>)}
                  </div>
                )}
                <div className="row gap8">
                  {taskOpen(tk.status) ? (
                    <>
                      <button className="btn small" onClick={() => copyPrompt(tk.id, tk.id)}><Icon name="doc.on.clipboard" size={11} />{copied === tk.id ? "已複製" : "複製給 Claude Code"}</button>
                      {manage && <button className="btn small danger" disabled={busy} onClick={() => run(() => cancelTask(tk.id))}>取消任務</button>}
                      {manage && tk.status !== "queued" && <button className="btn small" disabled={busy} onClick={() => run(() => requeueTask(tk.id))}>退回待領取</button>}
                    </>
                  ) : manage && <button className="btn small" disabled={busy} onClick={() => run(() => requeueTask(tk.id))}>重新排入</button>}
                </div>
              </div>
            )}
          </div>
        ))}
      </Card>
    </div>
  );
}

// MARK: - 編輯角色

function EditSheet({ original, onClose, onSaved }: { original: Agent; onClose: () => void; onSaved: (id?: string) => void }) {
  const [base, setBase] = useState(original); // 草稿是從哪一份改的
  const [draft, setDraft] = useState<Agent>(() => agentDraft(original));
  const [conflict, setConflict] = useState<{ current?: Agent }>();
  const [notice, setNotice] = useState<string>();
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [needTransfer, setNeedTransfer] = useState<Partial<Record<AgentTaskStatus, number>>>(); // 刪角色 409:名下有任務,要先轉移
  const allAgents = useAuto().agents?.agents ?? [];
  const { data: cab } = useQuery(cabinetQuery);
  const { busy, error, run, setError } = useRun();
  const isNew = !original.id;
  const set = (p: Partial<Agent>) => setDraft((d) => ({ ...d, ...p }));
  const setRoutine = (id: string, p: Partial<AgentRoutine>) => setDraft((d) => ({ ...d, routines: d.routines.map((r) => (r.id === id ? { ...r, ...p } : r)) }));
  const titled = draft.routines.filter((r) => r.title.trim()); // 沒標題的不存
  const timesReady = titled.every(routineTimeReady);
  const save = () => run(async () => {
    const a = { ...draft, name: draft.name.trim(), routines: titled.map(routineForSave) };
    setConflict(undefined);
    setNotice(undefined);
    try {
      const r = await saveAgent({ ...a, baseRevision: base.revision });
      onSaved(r?.id ?? a.id);
      onClose();
    } catch (e) {
      const c = agentConflict(e);
      if (!c) throw e;
      setConflict(c);
      throw new Error(conflictText(c));
    }
  });
  const rebase = (latest: Agent) => {
    const r = rebaseAgentDraft(base, draft, latest);
    setDraft(r.draft);
    setBase(latest);
    setConflict(undefined);
    setError(undefined);
    setNotice(rebasedText(r.clashes));
  };
  const del = () => run(async () => {
    try {
      await deleteAgent(original.id);
      onClose();
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && e.data?.code === "agentHasTasks") { // 名下有任務:跳出「轉移給…」再重送
        setConfirmDelete(false);
        setNeedTransfer((e.data.taskCounts ?? {}) as Partial<Record<AgentTaskStatus, number>>);
        return;
      }
      throw e;
    }
  });
  return (
    <Modal open onClose={onClose} width={640}>
      <ModalTitle>{isNew ? "新增角色" : `編輯「${original.name}」`}</ModalTitle>
      <div className="grid g2">
        <label className={fieldClass}><span>名稱</span><input className="input" value={draft.name} placeholder="例如 訪客分析師" onChange={(e) => set({ name: e.target.value })} /></label>
        <label className={fieldClass}><span>職責</span><input className="input" value={draft.role} placeholder="一句話說明" onChange={(e) => set({ role: e.target.value })} /></label>
      </div>
      <div className={fieldClass}><span>圖示</span>
        <div className="row gap4 wrap">{SYMBOLS.map((s) => (
          <button key={s} className={"btn " + css.symbolBtn + (draft.symbol === s ? " " + css.picked : "")} onClick={() => set({ symbol: s })}><Icon name={s} size={15} /></button>
        ))}</div>
      </div>
      <div className={fieldClass}><span>顏色</span>
        <div className="row gap6">{PALETTE.map((c) => (
          <button key={c} title={c} onClick={() => set({ color: c })} className={css.swatch + (draft.color === c ? " " + css.picked : "")} style={{ background: color(c) }} />
        ))}</div>
      </div>
      <label className="row gap6"><input type="checkbox" checked={draft.active} onChange={(e) => set({ active: e.target.checked })} />啟用(停用時例行任務不會排)</label>
      <label className={fieldClass}><span>角色設定(給 AI 的說明,Markdown)</span><AutoTextarea minRows={6} maxRows={20} value={draft.instructions} onChange={(v) => set({ instructions: v })} /></label>
      <div className={fieldClass}>
        <span>文件櫃存取範圍</span>
        <DocAccessEditor layout={Array.isArray(cab?.layout) ? cab!.layout : []} access={draft.docAccess} onChange={(docAccess) => set({ docAccess })} />
        <span className="caption muted">對應這個組織文件櫃的區塊與頁籤。頁籤沒設定時跟著區塊。角色用 MCP 讀寫文件時只能碰這些範圍。</span>
      </div>
      <div className={fieldClass}>
        <span>例行任務</span>
        {draft.routines.map((r) => (
          <div key={r.id} className={"col gap6 " + css.box}>
            <div className="row gap6">
              <input type="checkbox" checked={r.enabled} onChange={(e) => setRoutine(r.id, { enabled: e.target.checked })} />
              <input className="input grow" placeholder="例行任務標題" value={r.title} onChange={(e) => setRoutine(r.id, { title: e.target.value })} />
              <button className={iconButtonClass.normal} title="刪除" onClick={() => setDraft((d) => ({ ...d, routines: d.routines.filter((x) => x.id !== r.id) }))}><Icon name="trash" size={13} color="var(--red)" /></button>
            </div>
            <div className="row gap6">
              <select className={"select " + css.minW120} value={r.kind} onChange={(e) => setRoutine(r.id, { kind: e.target.value as RoutineKind })}>
                {(Object.keys(ROUTINE_KIND_LABEL) as RoutineKind[]).map((k) => <option key={k} value={k}>{ROUTINE_KIND_LABEL[k]}</option>)}
              </select>
              {r.kind === "weekly" && (
                <select className="select" value={r.weekday} onChange={(e) => setRoutine(r.id, { weekday: +e.target.value })}>
                  {WEEKDAYS.map((w, i) => <option key={i} value={i + 1}>週{w}</option>)}
                </select>
              )}
              {r.kind === "hourly" ? (
                <label className="row gap4">每 <IntInput className={"input " + css.w72} min={1} max={48} value={r.everyHours} onChange={(everyHours) => setRoutine(r.id, { everyHours })} /> 小時</label>
              ) : (
                <span className="row gap4">
                  <IntInput className={"input " + css.w72} aria-label="時" min={0} max={23} value={r.hour} onChange={(hour) => setRoutine(r.id, { hour })} />:
                  <IntInput className={"input " + css.w72} aria-label="分" min={0} max={59} step={5} value={r.minute} onChange={(minute) => setRoutine(r.id, { minute })} />
                </span>
              )}
            </div>
            <AutoTextarea ariaLabel="排程任務說明" minRows={1} placeholder="要做什麼(給 AI 的任務說明)" value={r.instructions} onChange={(v) => setRoutine(r.id, { instructions: v })} />
          </div>
        ))}
        <button className={"btn link " + css.start} onClick={() => setDraft((d) => ({ ...d, routines: [...d.routines, newRoutine()] }))}><Icon name="plus" size={12} />新增例行任務</button>
      </div>
      <ErrorText>{error}</ErrorText>
      {conflict?.current && <button className={"btn " + css.start} onClick={() => rebase(conflict.current!)}>併入別人的修改(保留我改過的欄位)</button>}
      {notice && <span className="caption c-warn">{notice}</span>}
      {!timesReady && <span className="caption muted">請填好例行任務的時間。</span>}
      <div className="row gap8">
        {!isNew && <button className="btn danger" onClick={() => setConfirmDelete(true)}>刪除角色</button>}
        <div className="grow" />
        <button className="btn" onClick={onClose}>取消</button>
        <button className="btn primary" disabled={!draft.name.trim() || !timesReady || busy} onClick={save}>儲存</button>
      </div>
      {needTransfer && <TransferTasksModal mode="delete" from={original} agents={allAgents} counts={needTransfer} onClose={() => setNeedTransfer(undefined)} onDone={() => { setNeedTransfer(undefined); onClose(); }} />}
      <Modal open={confirmDelete} onClose={() => setConfirmDelete(false)} width={400} title={`刪除「${original.name}」?名下有任務時要先轉移給其他角色。`}>
        <div className={"row gap8 " + css.end}>
          <button className="btn" onClick={() => setConfirmDelete(false)}>取消</button>
          <button className="btn red" disabled={busy} onClick={del}>刪除</button>
        </div>
      </Modal>
    </Modal>
  );
}

/** 角色的文件櫃存取範圍編輯器(Swift 的 DocAccessEditor) */
export function DocAccessEditor({ layout, access, onChange }: { layout: CabinetSection[]; access: Record<string, DocAccess>; onChange: (a: Record<string, DocAccess>) => void }) {
  const picker = (title: string, key: string, inherited?: DocAccess, indent?: boolean) => (
    <div key={key} className={"row gap8 " + css.pickerRow + (indent ? " " + css.pickerIndent : "")}>
      <span className={"grow " + css.pickerLabel}>{title}</span>
      <select className={"select " + css.pickerSelect} value={access[key] ?? ""} onChange={(e) => {
        const n = { ...access };
        if (e.target.value) n[key] = e.target.value as DocAccess; else delete n[key];
        onChange(n);
      }}>
        <option value="">{inherited ? `跟區塊(${DOC_ACCESS_LABEL[inherited]})` : key.startsWith("/") ? "跟區塊(不能存取)" : "不能存取"}</option>
        {key.startsWith("/") && inherited && inherited !== "none" && <option value="none">不能存取</option>}
        <option value="read">可讀</option>
        <option value="write">可讀寫</option>
      </select>
    </div>
  );
  if (!layout.length) return <span className="caption muted">讀不到文件櫃結構</span>;
  return (
    <div className={"col " + css.box}>
      {layout.map((s) => s.tabs.length === 0 ? picker(s.label, s.id) : (
        <Fragment key={s.id}>
          <details className={disclosureClass.chevron}>
            <summary className={css.grow1}>{picker(s.label + "(整個區塊)", s.id)}</summary>
            {s.tabs.map((t) => picker(tabTitle(t), t.path, access[s.id], true))}
          </details>
        </Fragment>
      ))}
    </div>
  );
}

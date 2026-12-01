// 執行日誌頁籤上方:回報過的 runner(使用者自己電腦上的 omixor-runner)、遠端控制與各角色的設定(RunnerSettings.tsx)。
// 暫停、停止:擁有者或組織管理員;恢復、啟動:只有擁有者,而且那台電腦在本機打開允許遠端啟動。指令下次回報時(約 10 秒)才會取走。
import { useState } from "react";
import { useRun } from "../../api";
import { sendRunnerCommand } from "../../server/runners";
import { Card } from "../../components/Card";
import { useConfirm } from "../../components/Confirm";
import { EmptyState } from "../../components/EmptyState";
import { ErrorText } from "../../components/ErrorText";
import { Pill } from "../../components/Pill";
import { useDirectory } from "../../lib/directory";
import { relative } from "../../lib/format";
import { taskOpen, type AgentTask, type RunnerCommandAction, type RunnerHeld, type RunnerInfo } from "../../models";
import css from "./automation.module.css";
import { useAuto } from "./autoShared";
import { heldStart, holdReason, runnerActions } from "./runLogModel";
import { RunnerSettings } from "./RunnerSettings";
import { StartConfirm } from "./StartConfirm";

const ACTION_LABEL: Record<RunnerCommandAction, string> = { pause: "暫停", resume: "恢復", stop: "停止", start: "啟動" };

export function Runners({ runners, openTask }: { runners: RunnerInfo[]; openTask: (taskId: string) => void }) {
  return (
    <Card title="執行的電腦" subtitle="在自己電腦上執行 omixor-runner run,這裡就看得到">
      {runners.length === 0
        ? <EmptyState title="還沒有 runner 回報過" icon="clock" message="角色自動執行跑在使用者自己的電腦上(omixor-runner);執行中時會出現在這裡。" />
        : <div className="col">{runners.map((r) => <RunnerRow key={r.id} r={r} openTask={openTask} />)}</div>}
    </Card>
  );
}

function RunnerRow({ r, openTask }: { r: RunnerInfo; openTask: (taskId: string) => void }) {
  const { busy, error, run } = useRun();
  const [dialog, confirm] = useConfirm();
  const [taskId, setTaskId] = useState("");
  const [starting, setStarting] = useState<{ taskId: string; reason?: string }>();
  const [settings, setSettings] = useState(false);
  const queued = (useAuto().agents?.tasks ?? []).filter((t) => taskOpen(t.status) && t.status === "queued");
  const held = (r.held ?? []).flatMap((h) => queued.filter((t) => t.id === h.taskId).map((t) => ({ ...h, task: t })));
  const confirmStart = (t: AgentTask, reason?: string) => setStarting({ taskId: t.id, reason });
  const actions = runnerActions(r);
  const send = (name: RunnerCommandAction, task?: string, digest?: string) =>
    run(() => sendRunnerCommand(r.id, { action: name, ...(task ? { taskId: task } : {}), ...(digest ? { digest } : {}) }));
  const click = (name: RunnerCommandAction) => {
    if (name === "stop") {
      confirm({ title: `停止 ${r.taskId}?任務會回報「需要協助」(人工停止)。`, buttons: [{ label: "停止", danger: true, onClick: () => void send("stop", r.taskId) }] });
    } else if (name === "start") {
      const t = queued.find((x) => x.id === taskId);
      if (t) confirmStart(t, r.held?.find((h) => h.taskId === t.id)?.reason);
    } else void send(name);
  };
  return (
    <div className="col">
      <div className={"row gap8 wrap " + css.recordRow}>
        <span className="grow ellipsis">{r.name || r.id}<span className="caption muted"> · {r.owner?.name || r.owner?.handle || "未知"}</span></span>
        <Pill text={r.online ? "在線" : "離線"} color={r.online ? "green" : "gray"} />
        {r.paused && <Pill text="已暫停" color="orange" />}
        {r.taskId ? <button className="btn link mono" onClick={() => openTask(r.taskId!)}>{r.taskId}</button> : <span className="caption muted">閒置</span>}
        {!r.isOwner && r.canControl && <span className="caption muted" title="恢復與啟動會讓那台電腦開始執行,只有它的擁有者可以做">只能暫停、停止</span>}
        {!r.remoteControl && r.isOwner && <span className="caption muted" title="在那台電腦執行 omixor-runner config remote on 才能從網頁恢復、啟動">未允許遠端啟動</span>}
        {r.logsOff && <span className="caption muted" title="那台電腦執行了 omixor-runner config logs off:執行紀錄只有摘要,只能在那台電腦打開">日誌不上傳</span>}
        {r.pendingCommand && <Pill text={`等待${ACTION_LABEL[r.pendingCommand]}`} color="secondary" />}
        <span className={"caption muted " + css.w90 + " " + css.right} title="最後回報">{relative(r.lastSeen)}</span>
        {actions.includes("start") && (
          <select className="select" aria-label="要啟動的任務" value={taskId} onChange={(e) => setTaskId(e.target.value)}>
            <option value="">選任務…</option>
            {queued.map((t) => <option key={t.id} value={t.id}>{t.id} {t.title}</option>)}
          </select>
        )}
        {actions.map((a) => (
          <button key={a} className={"btn small" + (a === "stop" ? " danger" : "")} disabled={busy || (a === "start" && !queued.some((t) => t.id === taskId))} onClick={() => click(a)}>{ACTION_LABEL[a]}</button>
        ))}
        {r.canControl && <button className="btn small" aria-expanded={settings} onClick={() => setSettings(!settings)}>{settings ? "收合設定" : "角色設定"}</button>}
      </div>
      {held.map((h) => <HeldRow key={h.taskId} h={h} task={h.task} r={r} busy={busy} openTask={openTask} start={() => confirmStart(h.task, h.reason)} />)}
      {settings && r.canControl && <RunnerSettings runnerId={r.id} />}
      <ErrorText>{error}</ErrorText>
      {dialog}
      {starting && (
        <StartConfirm runnerId={r.id} runnerName={r.name || r.id} {...starting} onClose={() => setStarting(undefined)}
          onStart={(digest) => { setStarting(undefined); void send("start", starting.taskId, digest); }} />
      )}
    </div>
  );
}

function HeldRow({ h, task, r, busy, openTask, start }: { h: RunnerHeld; task: AgentTask; r: RunnerInfo; busy: boolean; openTask: (taskId: string) => void; start: () => void }) {
  const dir = useDirectory();
  const how = heldStart(r, task.id);
  return (
    <div className={"row gap8 wrap " + css.recordRow}>
      <Pill text="等擁有者開始" color="orange" />
      <button className="btn link mono" onClick={() => openTask(task.id)}>{task.id}</button>
      <span className="grow ellipsis" title={holdReason(h.reason)}>{task.title}<span className="caption muted"> · {holdReason(h.reason)}</span></span>
      <span className="caption muted ellipsis">派發者 {dir.authorName(task.createdBy)}</span>
      {how.button
        ? <button className="btn small primary" disabled={busy} onClick={start}>開始</button>
        : <span className="caption muted">{how.hint}</span>}
    </div>
  );
}

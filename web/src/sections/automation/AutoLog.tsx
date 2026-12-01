// AI 自動化 › 執行日誌:omixor-runner 回報的執行的電腦與任務紀錄(每台最近 50 筆),可依角色、結果篩選;
// 每筆可展開成工具呼叫的時間線。網址:?tab=log&run=<runnerId:runId>(展開哪一筆,一次一筆)、&logRole=<角色 id>、&outcome=done|blocked|error。
import { useEffect } from "react";
import { useQuery } from "../../api";
import { runnersQuery } from "../../server/runners";
import { Card } from "../../components/Card";
import { EmptyState } from "../../components/EmptyState";
import { ErrorText } from "../../components/ErrorText";
import { Icon } from "../../components/Icon";
import { Pill } from "../../components/Pill";
import { dateTime, durationZh } from "../../lib/format";
import { useRouteChoice, useRouteParam } from "../../lib/nav";
import type { RunnerRun } from "../../models";
import css from "./automation.module.css";
import { RunLogPanel, RunWarnings } from "./RunLog";
import { Runners } from "./Runners";
import { OUTCOME_FILTERS, OUTCOME_FILTER_LABEL, filterRuns, runRoles, shownOutcome, type OutcomeFilter } from "./runLogModel";

/** runner 回報不寫動態(不會有即時通知):開著這一頁時自己定期重讀 */
const RELOAD_MS = 10_000;

export function AutoLog({ openTask }: { openTask: (taskId: string) => void }) {
  const { data: v, error: err, reload } = useQuery(runnersQuery, { topics: ["agents", "orgs"] });
  const [role, setRole] = useRouteParam("logRole");
  const [outcome, setOutcome] = useRouteChoice<OutcomeFilter>("outcome", OUTCOME_FILTERS, "all");
  const [openRun, setOpenRun] = useRouteParam("run");
  useEffect(() => {
    const t = window.setInterval(() => { if (document.visibilityState === "visible") reload(); }, RELOAD_MS);
    return () => window.clearInterval(t);
  }, [reload]);
  if (!v) return err ? <div className={"col " + css.tabPage}><ErrorText>{err}</ErrorText></div> : <div className={"muted " + css.loading}>載入中…</div>;
  const rows = filterRuns(v.runs, role ?? "", outcome);
  const key = (r: RunnerRun) => `${r.runnerId}:${r.runId}`;
  return (
    <div className={"col gap12 " + css.tabPage}>
      <ErrorText>{err}</ErrorText>
      <Runners runners={v.runners} openTask={openTask} />
      <Card title="執行日誌" subtitle={v.runs.length ? `${rows.length} / ${v.runs.length} 筆` : undefined}>
        {v.runs.length === 0
          ? <EmptyState title="還沒有執行紀錄" icon="clock" message="角色自動執行過的任務會出現在這裡。" />
          : <>
            <div className="row gap8">
              <select className="select" value={role ?? ""} onChange={(e) => setRole(e.target.value || undefined)}>
                <option value="">全部角色</option>{runRoles(v.runs).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
              </select>
              <select className="select" value={outcome} onChange={(e) => setOutcome(e.target.value as OutcomeFilter)}>
                {OUTCOME_FILTERS.map((o) => <option key={o} value={o}>{OUTCOME_FILTER_LABEL[o]}</option>)}
              </select>
            </div>
            {rows.length === 0 && <span className="muted">沒有符合的紀錄</span>}
            <div className="col">
              {rows.map((r) => <RecordRow key={key(r)} r={r} o={shownOutcome(r, v.runners)} openTask={openTask}
                open={key(r) === openRun} toggle={() => setOpenRun(key(r) === openRun ? undefined : key(r))} />)}
            </div>
          </>}
      </Card>
    </div>
  );
}

function RecordRow({ r, o, open, toggle, openTask }: { r: RunnerRun; o: ReturnType<typeof shownOutcome>; open: boolean; toggle: () => void; openTask: (taskId: string) => void }) {
  return (
    <div className="col">
      <div className={"row gap8 " + css.recordRow}>
        <Icon name={o.icon} size={13} color={`var(--${o.color})`} />
        <button className="btn link mono" onClick={() => openTask(r.taskId)}>{r.taskId}</button>
        <span className="ellipsis grow" title={r.error || r.title}>{r.title}{r.error ? <span className="caption muted"> · {r.error}</span> : null}</span>
        <RunWarnings r={r} />
        <span className={"caption muted ellipsis " + css.w90} title={r.runnerName}>{r.agentName}</span>
        <Pill text={o.label} color={o.color} />
        <span className={"caption muted num " + css.w80 + " " + css.right} title="耗時">{durationZh(r.durationSeconds)}</span>
        <span className={"caption muted num " + css.w60 + " " + css.right} title="Claude 估計花費(換算成 API 價格;用訂閱不另外收費)">${(r.costUsd ?? 0).toFixed(2)}</span>
        <span className={"caption muted " + css.w90 + " " + css.right}>{dateTime(r.finishedAt ?? r.startedAt)}</span>
        <button className="btn small" onClick={toggle}>{open ? "收合" : `執行日誌 ${r.entryCount}`}</button>
      </div>
      {open && <RunLogPanel runnerId={r.runnerId} runId={r.runId} />}
    </div>
  );
}

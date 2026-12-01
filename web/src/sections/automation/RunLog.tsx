// 一筆執行的日誌:警示標籤與展開的時間線(執行日誌頁籤使用)。完整日誌用到才向核心讀(runner_run),不預先抓。
import { useQuery } from "../../api";
import { runnerRunQuery } from "../../server/runners";
import { ErrorText } from "../../components/ErrorText";
import { Pill } from "../../components/Pill";
import { dateTime } from "../../lib/format";
import type { RunLogEntry, RunnerRun } from "../../models";
import css from "./automation.module.css";

/** 一眼看出這筆執行有問題:角色沒回報(由 runner 補)、整個過程沒呼叫任何工具 */
export function RunWarnings({ r }: { r: RunnerRun }) {
  return (
    <>
      {r.reportedBy === "runner" && <Pill text="由 runner 補回報" color="orange" icon="exclamationmark.triangle" />}
      {r.outcome !== "running" && r.toolCalls === 0 && r.serverCalls === 0 && <Pill text="沒有呼叫任何工具" color="red" icon="exclamationmark.triangle" />}
    </>
  );
}

/** 展開的執行日誌:依序的時間線;文字摘錄預設收合 */
export function RunLogPanel({ runnerId, runId }: { runnerId: string; runId: string }) {
  const { data: log, error: err } = useQuery(runnerRunQuery({ runner: runnerId, run: runId }), { topics: ["runners"] });
  if (err) return <ErrorText>{err}</ErrorText>;
  if (!log) return <span className="caption muted">讀取中…</span>;
  const entries = log.entries ?? [];
  return (
    <div className={"col gap6 " + css.runLog}>
      <span className="caption muted">
        {log.model || "模型未知"}{log.logsOff ? "" : ` · MCP ${log.mcpStatus || "未知"}`} · 工具呼叫 {log.toolCalls}、伺服器確認 {log.serverCalls}
        · 回報者 {log.reportedBy === "role" ? "角色自己" : log.reportedBy === "runner" ? "runner 補回報" : "未知"}
        {log.truncated ? " · 項目過多,有些已省略" : ""}
      </span>
      {log.error && <span className="caption c-warn">{log.error}</span>}
      {log.logsOff
        ? <span className="caption muted">那台電腦關閉了日誌上傳(omixor-runner config logs off),這筆只有摘要;完整日誌在那台電腦用 omixor-runner log 看。</span>
        : log.detailHidden
        ? <span className="caption muted">日誌內容只有這台 runner 的擁有者與組織管理員看得到。</span>
        : entries.map((e, i) => <RunLogLine key={i} e={e} />)}
    </div>
  );
}

const LOG_KIND: Record<string, string> = { start: "開始", text: "文字", tool_call: "呼叫", tool_result: "結果", server_call: "伺服器", error: "錯誤", end: "結束" };

function RunLogLine({ e }: { e: RunLogEntry }) {
  const bad = e.status === "error" || e.kind === "error";
  if (e.kind === "text") {
    return <details className="caption"><summary className="muted">{dateTime(e.at)} 文字:{(e.text ?? "").slice(0, 40)}…</summary><span className={css.output}>{e.text}</span></details>;
  }
  return (
    <div className={"row gap8 caption " + (bad ? "c-warn" : "")}>
      <span className={"muted num " + css.w110}>{dateTime(e.at)}</span>
      <span className={css.w60}>{LOG_KIND[e.kind] ?? e.kind}</span>
      {e.tool && <span className="mono">{e.tool}</span>}
      {e.args && <span className="muted ellipsis grow" title={e.args}>{e.args}</span>}
      {e.status && <Pill text={e.status === "ok" ? "ok" : "error"} color={e.status === "ok" ? "green" : "red"} />}
      {e.kind !== "tool_call" && e.text && <span className={"ellipsis grow " + (bad ? "" : "muted")} title={e.text}>{e.text}</span>}
    </div>
  );
}

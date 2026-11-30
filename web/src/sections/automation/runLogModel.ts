// 「執行日誌」頁籤的純邏輯:結果的呈現、依角色與結果篩選、紀錄裡出現過的角色、一台 runner 能下哪些指令。
// 不碰 React、不碰網路,node 測試直接跑(contract/runLog.test.ts)。
import type { RunnerCommandAction, RunnerInfo, RunnerRun } from "../../models";

/** 一筆執行的結果:顯示文字、顏色、圖示(沒列到的結果值照原字串顯示) */
export const OUTCOME: Record<string, { label: string; color: string; icon: string }> = {
  running: { label: "執行中", color: "blue", icon: "arrow.triangle.2.circlepath" },
  done: { label: "完成", color: "green", icon: "checkmark.circle" },
  blocked: { label: "需要協助", color: "orange", icon: "hand.raised" },
  error: { label: "錯誤", color: "red", icon: "exclamationmark.triangle" },
};
export const outcomeOf = (outcome: string) => OUTCOME[outcome] ?? { label: outcome, color: "gray", icon: "questionmark.circle" };

/** 紀錄還寫著執行中、但那台 runner 沒在線或沒在跑它:中途斷掉,沒有回報結果 */
export const shownOutcome = (r: Pick<RunnerRun, "outcome" | "runnerId" | "taskId">, runners: Pick<RunnerInfo, "id" | "online" | "taskId">[]) =>
  r.outcome === "running" && !runners.some((x) => x.id === r.runnerId && x.online && x.taskId === r.taskId)
    ? { label: "沒有回報結果", color: "gray", icon: "questionmark.circle" }
    : outcomeOf(r.outcome);

/** 結果篩選的選項(網址 ?outcome=…):all 不篩 */
export const OUTCOME_FILTERS = ["all", "done", "blocked", "error"] as const;
export type OutcomeFilter = (typeof OUTCOME_FILTERS)[number];
export const OUTCOME_FILTER_LABEL: Record<OutcomeFilter, string> = { all: "全部結果", done: OUTCOME.done.label, blocked: OUTCOME.blocked.label, error: OUTCOME.error.label };

/** 依角色(空字串 = 全部)與結果篩選,順序不變(後端已由新到舊) */
export const filterRuns = <T extends Pick<RunnerRun, "agentId" | "outcome">>(runs: T[], agentId: string, outcome: OutcomeFilter): T[] =>
  runs.filter((r) => (!agentId || r.agentId === agentId) && (outcome === "all" || r.outcome === outcome));

/** 紀錄裡出現過的角色(依第一次出現的順序,同一個角色只列一次) */
export function runRoles(runs: Pick<RunnerRun, "agentId" | "agentName">[]): { id: string; name: string }[] {
  const seen = new Map<string, string>();
  for (const r of runs) if (!seen.has(r.agentId)) seen.set(r.agentId, r.agentName);
  return [...seen].map(([id, name]) => ({ id, name }));
}

/** 這台 runner 現在能下哪些指令(畫面的按鈕;真正的檢查在核心與 runner 本機) */
export function runnerActions(r: Pick<RunnerInfo, "canControl" | "isOwner" | "online" | "paused" | "remoteControl" | "taskId" | "pendingCommand">): RunnerCommandAction[] {
  if (!r.canControl || !r.online) return [];
  // 恢復、啟動會讓那台電腦開始執行:只有擁有者,而且那台要在本機打開允許遠端啟動
  const canStart = r.isOwner && r.remoteControl;
  const out: RunnerCommandAction[] = [];
  if (!r.paused) out.push("pause");
  else if (canStart) out.push("resume");
  if (r.taskId) out.push("stop");
  else if (canStart) out.push("start");
  // 上一個指令還沒取走:只剩能蓋掉 resume、start 的暫停與停止
  if (!r.pendingCommand) return out;
  return r.pendingCommand === "resume" || r.pendingCommand === "start" ? out.filter((a) => a === "pause" || a === "stop") : [];
}

/** runner 不自動執行一個任務的原因(core/model/task_origin.go 的 Hold*、Origin*) */
const HOLD_REASON: Record<string, string> = {
  unknown: "不能確認是擁有者派的(角色或系統建立、轉移、匯入、升級前的任務)",
  others: "有其他人派工或寫過內容",
  linked: "連到的 Issue 或任務有其他人或角色寫的內容",
  server: "server 版本太舊,沒有提供任務來源",
  routine: "例行任務的內容和目前的定義不一樣",
  role: "角色定義還沒在那台電腦核可(omixor-runner approve <角色>)",
};
export const holdReason = (reason: string) => HOLD_REASON[reason] ?? reason;

/** 有任何一台 runner 把這個任務列為等擁有者開始 */
export const isHeld = (runners: Pick<RunnerInfo, "held">[], taskId: string) => runners.some((r) => r.held?.some((h) => h.taskId === taskId));

/** 等擁有者開始的任務在網頁上能怎麼開始:按鈕,或不能按的說明 */
export function heldStart(r: Pick<RunnerInfo, "canControl" | "isOwner" | "online" | "paused" | "remoteControl" | "taskId" | "pendingCommand" | "pendingTaskId">, taskId: string): { button: boolean; hint: string } {
  if (!r.isOwner) return { button: false, hint: "只有這台的擁有者能開始" };
  const local = `在那台電腦執行 omixor-runner start ${taskId}`;
  if (!r.online) return { button: false, hint: `runner 離線;${local}` };
  if (!r.remoteControl) return { button: false, hint: `未允許遠端啟動;${local}` };
  if (runnerActions(r).includes("start")) return { button: true, hint: "" };
  // 按了開始、runner 還沒來取指令:它是閒著的,不是忙碌
  if (r.pendingCommand === "start" && r.pendingTaskId === taskId) return { button: false, hint: "已送出開始指令,等 runner 取走" };
  if (r.taskId) return { button: false, hint: "runner 忙碌中,做完才能開始" };
  return { button: false, hint: "上一個指令還在等 runner 取走,之後才能開始" };
}

// 例行任務時間欄位的純邏輯(AutoAgents 的編輯角色用;contract/intInput.test.ts)。
import type { AgentRoutine } from "../../models";

const TIME_DEFAULTS = { hour: 9, minute: 0, everyHours: 6 } as const;

/** 這個種類用得到的時間欄位 */
const usedFields = (r: Pick<AgentRoutine, "kind">) => (r.kind === "hourly" ? (["everyHours"] as const) : (["hour", "minute"] as const));

/** 用得到的時間欄位都填好了(IntInput 空的或超出範圍時是 NaN) */
export const routineTimeReady = (r: AgentRoutine): boolean => usedFields(r).every((k) => Number.isFinite(r[k]));

/** 送出前:另一個種類留下的空欄位換回預設值(NaN 送出去會變 null) */
export function routineForSave(r: AgentRoutine): AgentRoutine {
  const out = { ...r };
  for (const k of ["hour", "minute", "everyHours"] as const) if (!Number.isFinite(out[k])) out[k] = TIME_DEFAULTS[k];
  return out;
}

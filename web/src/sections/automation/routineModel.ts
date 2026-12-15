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

/**
 * 每週的 weekday 夾回 1–7、沒給(0)用星期一(2;1 = 星期日)。規則同核心的 AgentRoutine.WithValidTime,
 * 畫面上的排程文字與下次時間都先過這裡,才不會和核心實際排的時間不一樣
 */
export function routineWithValidWeekday(r: AgentRoutine): AgentRoutine {
  if (r.kind !== "weekly") return r;
  return { ...r, weekday: Math.min(7, Math.max(1, r.weekday === 0 ? 2 : r.weekday)) };
}

/** 整數且在範圍內(伺服器舊資料可能是 weekday=0 之類) */
const within = (n: number, min: number, max: number) => Number.isInteger(n) && n >= min && n <= max;

/**
 * 上次排程(沒有就從建立時間)之後的下一個時間點;時間設定不正確回 undefined。
 * 和核心的 AgentRoutine.NextRun 一樣最多往後找 8 天,不能用條件迴圈(設定不正確時永遠找不到,畫面卡死)。
 */
export function nextRun(routine: AgentRoutine): Date | undefined {
  const r = routineWithValidWeekday(routine);
  const base = new Date(r.lastRunAt ?? r.createdAt ?? Date.now());
  if (r.kind === "hourly") return new Date(base.getTime() + Math.max(1, r.everyHours) * 3600000);
  if (!within(r.hour, 0, 23) || !within(r.minute, 0, 59) || (r.kind === "weekly" && !within(r.weekday, 1, 7))) return undefined;
  for (let i = 0; i <= 8; i++) {
    const d = new Date(base);
    d.setDate(d.getDate() + i);
    d.setHours(r.hour, r.minute, 0, 0);
    if (d > base && (r.kind === "daily" || d.getDay() === r.weekday - 1)) return d;
  }
  return undefined;
}

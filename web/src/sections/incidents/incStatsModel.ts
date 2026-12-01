// 事件統計的純邏輯(IncStats 用;contract/incidentModel.test.ts)。

/** 每週趨勢的一格:[start, end) 毫秒;label 是這一格最後一天 */
export type Week = { start: number; end: number; label: string };

/** 最近 weeks 週,每格 7 個日曆天,最後一格含今天(用日期加減,日光節約時間不會偏) */
export function weekBuckets(now: number, weeks = 5): Week[] {
  const day = (offset: number) => {
    const d = new Date(now);
    d.setHours(0, 0, 0, 0);
    d.setDate(d.getDate() + offset);
    return d;
  };
  return Array.from({ length: weeks }, (_, i) => {
    const last = -7 * (weeks - 1 - i); // 這一格最後一天相對今天
    const d = day(last);
    return { start: day(last - 6).getTime(), end: day(last + 1).getTime(), label: `${d.getMonth() + 1}/${d.getDate()}` };
  });
}

/** 一格裡某個 SEV 開始的事件數(沒有開始時間的當作現在) */
export const countIn = (list: { sev: number; startedAt?: string }[], sev: number, w: Week, now: number): number =>
  list.filter((i) => {
    const at = i.startedAt ? new Date(i.startedAt).getTime() : now;
    return i.sev === sev && at >= w.start && at < w.end;
  }).length;

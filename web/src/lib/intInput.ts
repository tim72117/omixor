// 整數輸入框的純邏輯(components/IntInput 與 runner 角色設定共用)。打字中不代填、不收範圍,清得掉才改得了;
// 不碰 React,node 測試直接跑(contract/intInput.test.ts)。

/** 輸入框的原字串 → 整數;空的、不是整數、超出 min…max 回 undefined(不能送出) */
export function parseIntIn(raw: string, min: number, max: number): number | undefined {
  const t = raw.trim();
  const n = /^\d+$/.test(t) ? Number(t) : NaN;
  return n >= min && n <= max ? n : undefined;
}

/** 離開輸入框時:數字取整並收進 min…max;空的或不是數字原樣保留(讓畫面提示,不代填) */
export function settleIntIn(raw: string, min: number, max: number): string {
  const n = Number(raw);
  return raw.trim() && Number.isFinite(n) ? String(Math.max(min, Math.min(max, Math.round(n)))) : raw;
}

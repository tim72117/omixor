// 參數與網址的小工具(adapter.ts 與各頁面的轉換共用)。不依賴 React 與瀏覽器。
export type Args = Record<string, any>;

/** 網址的一段(路徑參數) */
export const seg = (s: unknown) => encodeURIComponent(String(s ?? ""));

/** 查詢字串:只放有給的字串(非空)或數字;順序照 keys */
export function query(args: Args, keys: string[]): string {
  const q = new URLSearchParams();
  for (const k of keys) {
    const v = args[k];
    if ((typeof v === "string" && v) || typeof v === "number") q.set(k, String(v));
  }
  const s = q.toString();
  return s ? "?" + s : "";
}

/** 只送有給的欄位;[畫面的名稱, REST 的名稱] 可以順便改名 */
export function pick(args: Args, keys: (string | [string, string])[]): Args {
  const out: Args = {};
  for (const k of keys) {
    const [from, to] = typeof k === "string" ? [k, k] : k;
    if (args[from] !== undefined) out[to] = args[from];
  }
  return out;
}

// 格式化(對應 Swift 的 Fmt)。原本分散在 bits.tsx(hm、shortDuration、num、percent)與 omixorKit.tsx(t、now、dur、pct…)。

/** ISO 字串 → 毫秒;空值是 NaN */
export const t = (iso?: string | null) => (iso ? new Date(iso).getTime() : NaN);
/** 同 t,但沒有時間時當作現在(用在「還沒結束」的區間,例如事件持續時間) */
export const tOrNow = (iso?: string | null) => (iso ? new Date(iso).getTime() : Date.now());
export const now = () => Date.now();

/** HH:mm(toLocaleTimeString;空值是「—」) */
export const hm = (iso?: string | null) => (iso ? new Date(iso).toLocaleTimeString("zh-TW", { hour: "2-digit", minute: "2-digit", hour12: false }) : "—");

/** Fmt.duration:45s、3m 5s、1h 2m;空值或 NaN 是「—」 */
export function dur(sec?: number | null): string {
  if (sec == null || isNaN(sec)) return "—";
  const s = Math.floor(sec);
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`;
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
}
/** 同 dur(bits.tsx 的舊名) */
export const shortDuration = dur;

/** Fmt.percent */
export const pct = (v: number, digits = 1) => `${v.toFixed(digits)}%`;
/** 同 pct(bits.tsx 的舊名) */
export const percent = pct;

/** Fmt.number:1.2k、3.4M */
export function num(v: number): string {
  if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(1)}M`;
  if (v >= 1000) return `${(v / 1000).toFixed(1)}k`;
  return v.toFixed(0);
}

export function monthDay(iso: string | number): string {
  const d = new Date(iso);
  return `${d.getMonth() + 1}月${d.getDate()}日`;
}
export function monthDayTime(iso: string | number): string {
  const d = new Date(iso);
  return `${monthDay(iso)} ${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}
/** HH:mm(自己補零;接受毫秒) */
export function hhmm(iso: string | number): string {
  const d = new Date(iso);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}
export function startOfDay(ms: number): number {
  const d = new Date(ms);
  d.setHours(0, 0, 0, 0);
  return d.getTime();
}
export const isToday = (iso: string) => startOfDay(t(iso)) === startOfDay(now());

// MARK: - 繁中相對時間與日期(原 src/fmt.ts、decisionModel.ts)

const rtf = new Intl.RelativeTimeFormat("zh-TW", { numeric: "auto", style: "short" });

/** 相對時間(Intl 短格式,有「現在」「前天」「上個月」、也有未來「1 小時後」);空值是「—」。與 relativeTimeZh 輸出不同,兩者並存 */
export function relative(iso?: string | null): string {
  if (!iso) return "—";
  const d = new Date(iso).getTime();
  const s = (d - Date.now()) / 1000;
  const a = Math.abs(s);
  if (a < 60) return rtf.format(Math.round(s), "second");
  if (a < 3600) return rtf.format(Math.round(s / 60), "minute");
  if (a < 86400) return rtf.format(Math.round(s / 3600), "hour");
  if (a < 86400 * 30) return rtf.format(Math.round(s / 86400), "day");
  return rtf.format(Math.round(s / (86400 * 30)), "month");
}

/** 相對時間(手寫繁中,只有過去):剛剛 / N 分鐘前 / … / N 年前;未來的時間視為剛剛;無效回「—」 */
export function relativeTimeZh(iso: string | undefined | null, now: number = Date.now()): string {
  if (!iso) return "—";
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return "—";
  const s = Math.max(0, (now - ts) / 1000);
  if (s < 60) return "剛剛";
  if (s < 3600) return Math.floor(s / 60) + " 分鐘前";
  if (s < 86400) return Math.floor(s / 3600) + " 小時前";
  if (s < 86400 * 30) return Math.floor(s / 86400) + " 天前";
  if (s < 86400 * 365) return Math.floor(s / (86400 * 30)) + " 個月前";
  return Math.floor(s / (86400 * 365)) + " 年前";
}

/** M/D HH:mm(24 小時制);空值是「—」 */
export function dateTime(iso?: string | null): string {
  if (!iso) return "—";
  return new Date(iso).toLocaleString("zh-TW", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false });
}

/** 中文時長:45 秒、3 分 5 秒、1 小時 2 分(四捨五入秒);與 dur(英文縮寫)輸出不同,兩者並存 */
export function durationZh(sec?: number | null): string {
  if (sec == null) return "—";
  const s = Math.round(sec);
  if (s < 60) return `${s} 秒`;
  if (s < 3600) return `${Math.floor(s / 60)} 分 ${s % 60} 秒`;
  return `${Math.floor(s / 3600)} 小時 ${Math.floor((s % 3600) / 60)} 分`;
}

// 粉絲專頁的資料格式與純函式(畫面與 contract 測試共用;不依賴 React 與瀏覽器)。格式對應後端 core/modules/facebook。
import { dateTime } from "../../lib/format.ts";
import { connectResultText } from "../../server/connect.ts";
import type { OrgCredential } from "../../server/credentials.ts";

/** 資料的新舊(後端每份讀取都帶):讀不到上游時是舊資料,限流另外標 */
export type Fresh = { fetchedAt?: string; stale?: boolean; rateLimited?: boolean; staleReason?: string };

export type FbPage = { id: string; name: string; category: string; link: string; picture: string; fanCount: number | null; followersCount: number | null; error?: string };
export type PagesRes = Fresh & { connected: boolean; apiVersion: string; pages: FbPage[] };

export type Metric = {
  key: string; label: string; metric: string | null; status: "ok" | "unavailable" | "deprecated"; total: number | null;
  values: { date: string; value: number }[]; breakdown: Record<string, number> | null; note: string | null;
};
export type Post = {
  id: string; pageId: string; message: string; createdTime: string | null; scheduledTime: string | null; permalink: string; picture: string;
  isPublished: boolean; statusType: string; reactions: number | null; comments: number | null; shares: number | null; engagement: number | null; insights: Metric[];
};
export type PagePosts = Fresh & { pageId: string; pageName: string; posts: Post[]; scheduled: Post[]; error?: string };
export type PostsRes = { pages: PagePosts[] };
export type PageInsights = Fresh & { pageId: string; pageName: string; period: string; metrics: Metric[]; since?: string; until?: string; error?: string };
export type InsightsRes = { pages: PageInsights[] };

export type DraftState = "draft" | "publishing" | "unconfirmed" | "scheduled" | "published" | "failed";
export type Draft = {
  id: string; pageId: string; pageName: string; message: string; link: string; imageAttachment: string; imageUrl: string; source: string; state: DraftState;
  scheduledAt: string | null; graphPostId: string; error: string; createdBy: string; createdAt: string; updatedAt: string; publishedBy: string; publishedAt: string | null;
  /** 每次寫入加一;存檔帶回去,後端擋掉舊版本 */
  version: number;
  /** 發佈中或結果不明的這一次是排程到何時;null = 立刻發佈 */
  publishAt?: string | null;
};
export type DraftList = { drafts: Draft[]; total: number };

/** view facebook(server.ts 的 facebookView) */
export type FacebookView = {
  orgId: string;
  settings: { apiVersion: string; effectiveVersion: string; pages: { id: string; name: string }[] };
  credential: OrgCredential; canEdit: boolean; canPublish: boolean; configured: boolean; error?: string | null;
  /** Meta 應用程式(App ID 與 secret)的憑證狀態 */
  appCredential: OrgCredential;
  /** 使用 Meta 登入的狀態(只有組織管理員有;讀不到是 null) */
  login: MetaLoginStatus | null;
};

// MARK: 使用 Meta 登入(同後端 login.go、login_routes.go)
export type MetaLoginStatus = { available: boolean; redirectUri: string; pending: boolean };

/** 回呼導回畫面時網址帶的參數(#/automation?tab=facebook&fb_connect=…) */
export const CONNECT_PARAM = "fb_connect";

/** 只認固定代碼(網址上的其他文字不顯示);ok 與沒有值是 undefined */
export const connectErrorText = (code: string | undefined): string | undefined => connectResultText("Meta", code);

/** 整頁導過去之前確認是 Meta 的授權頁;不是就丟錯 */
export function metaDialogUrl(url: string): string {
  if (!/^https:\/\/www\.facebook\.com\/v\d+\.\d+\/dialog\/oauth\?/.test(url)) throw new Error("伺服器回傳的授權網址不對");
  return url;
}

// MARK: 排程規則(同後端 publish.go:10 分鐘到 75 天之後)
export const MIN_LEAD_MS = 10 * 60 * 1000;
export const MAX_LEAD_MS = 75 * 24 * 60 * 60 * 1000;

/** 排程時間不合規則的說明(合規回 undefined);when 是 ISO 時間 */
export function scheduleProblem(when: string, now: number): string | undefined {
  const t = Date.parse(when);
  if (!when || Number.isNaN(t)) return "請選排程的日期與時間";
  if (t - now < MIN_LEAD_MS) return "排程時間至少要在 10 分鐘後";
  if (t - now > MAX_LEAD_MS) return "排程時間最多只能到 75 天後";
  return undefined;
}

/** <input type="datetime-local"> 的值(本地時間,例如 2026-12-01T10:00)→ 送給後端的 UTC 時間(沒有毫秒);空白或無效回空字串 */
export function localInputToIso(v: string): string {
  const d = new Date(v);
  return v && !Number.isNaN(d.getTime()) ? d.toISOString().replace(/\.\d{3}Z$/, "Z") : "";
}

/** ISO 時間 → datetime-local 的值(本地時間,到分鐘) */
export function isoToLocalInput(iso?: string | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

// MARK: 顯示
/** 成效指標的中文名稱(後端給英文標籤,畫面依 key 換) */
export const METRIC_LABEL: Record<string, string> = { reach: "觸及人數", views: "瀏覽次數", engagement: "貼文互動", followers: "追蹤數", new_followers: "新增追蹤", clicks: "點擊", reactions: "心情" };

export const metricLabel = (m: Pick<Metric, "key" | "label">) => METRIC_LABEL[m.key] ?? m.label;

/** 指標的值:沒有資料(被 Meta 淘汰或取不到)是「—」 */
export function metricValue(m: Pick<Metric, "status" | "total">): string {
  return m.status === "ok" && m.total != null ? Math.round(m.total).toLocaleString("zh-TW") : "—";
}

/** 指標取不到時的說明(已淘汰 / 無資料);取得到回 undefined */
export const metricStatusLabel = (m: Pick<Metric, "status">): string | undefined => (m.status === "deprecated" ? "已淘汰" : m.status === "unavailable" ? "無資料" : undefined);

/** 舊資料與限流的提醒(沒有就 undefined) */
export function freshNotice(f: Fresh | undefined): string | undefined {
  if (!f) return undefined;
  if (f.rateLimited) return "Facebook 限流,顯示的是快取的舊資料,稍後再重新整理";
  if (f.stale) return `讀不到 Facebook,顯示的是舊資料${f.staleReason ? `(${f.staleReason})` : ""}`;
  return undefined;
}

export const STATE_LABEL: Record<string, string> = { draft: "草稿", publishing: "發佈中", unconfirmed: "結果不明", scheduled: "已排程", published: "已發佈", failed: "失敗" };
export const STATE_COLOR: Record<string, string> = { publishing: "orange", unconfirmed: "orange", scheduled: "blue", published: "green", failed: "red" };

/** 草稿的標題行:文字第一行(超過 40 字截斷),沒有文字用連結或「(圖片)」 */
export function draftTitle(d: Pick<Draft, "message" | "link" | "imageAttachment">): string {
  const first = d.message.split("\n").find((l) => l.trim() !== "")?.trim();
  if (first) return first.length > 40 ? first.slice(0, 40) + "…" : first;
  return d.link || (d.imageAttachment ? "(圖片)" : "(空白草稿)");
}

/** 圖片欄位值:uploadImage 回的 /api/attachments/<id> 取出 id(後端也接受整段網址) */
export const attachmentId = (url: string) => url.replace(/^\/api\/attachments\//, "");

// MARK: 人工確認(同後端 publish_state.go 的 Draft.resolve)
export type ResolveOutcome = "published" | "retry";

/** 排程中但不知道貼文 id(人工確認出來的):「排程」分頁取消貼文對不到它,要在草稿上收掉 */
export const unlinkedSchedule = (d: Pick<Draft, "state" | "graphPostId">) => d.state === "scheduled" && !d.graphPostId;

const after = (iso: string | null | undefined, now: number) => !!iso && Date.parse(iso) > now;

/** 沒有貼文 id 的排程:時間到了才能說「已經發出去了」 */
export const scheduleDue = (d: Pick<Draft, "scheduledAt">, now: number) => !after(d.scheduledAt, now);

/** 確認框的內容 */
export function resolveDialog(d: Pick<Draft, "state" | "graphPostId" | "publishAt">, outcome: ResolveOutcome, now: number): { title: string; message: string; button: string } {
  if (unlinkedSchedule(d)) {
    return outcome === "retry"
      ? { title: "回到草稿?", message: "請先確認「排程」分頁和專頁都沒有這則貼文(還排著的要先在「排程」分頁取消),否則重發會變成兩則。這個動作不會取消 Facebook 上的排程。", button: "確認沒有,回到草稿" }
      : { title: "標記為已發佈?", message: "請先確認這則貼文已經出現在 Facebook 專頁上。", button: "標記為已發佈" };
  }
  if (outcome === "retry") {
    return { title: "允許重新發佈?", message: "請先確認 Facebook 專頁與「排程」分頁都沒有這則貼文,否則重發會變成兩則。", button: "確認沒有,可以重發" };
  }
  if (after(d.publishAt, now)) {
    return {
      title: "標記為已排程?",
      message: `請先確認「排程」分頁裡有這則貼文。草稿會記為「已排程」(${dateTime(d.publishAt!)}),不是已發佈。要取消時,先在「排程」分頁取消貼文,再回這份草稿把它收回。`,
      button: "標記為已排程",
    };
  }
  return { title: "標記為已發佈?", message: "請先確認這則貼文已經在 Facebook 專頁上。", button: "標記為已發佈" };
}

// Jira 匯入的資料格式與純邏輯(不依賴 React:contract 測試在 node 跑)。
// 後端一次只匯入一頁(最多 100 筆),還有下一頁就回 more / nextCursor;畫面照游標一頁一頁呼叫,每次之間等閘門的間隔。

/** 後端的閘門:同一個組織兩次匯入至少隔這麼久(core/modules/jira/import.go 的 gapBetweenImports),畫面等一下再呼叫下一頁 */
export const GAP_MS = 10_500;

/** 組織憑證的種類(核心 orgcreds 的 kind) */
export const JIRA_CRED_KIND = "jira";

export type JiraView = {
  configured: boolean; baseURL?: string; email?: string; auth?: string; cloud?: boolean; loggedIn?: boolean;
  account?: string | null; error?: string | null; canEdit?: boolean;
};
export type Project = { key: string; name: string };

/** 後端 POST …/import 的回應(缺欄位當 0 / 空) */
export type PageResult = {
  created?: number; updated?: number; skipped?: number; comments?: number; images?: number; fetched?: number; total?: number;
  errors?: { index: number; link: string; error: string }[]; fetchErrors?: { key: string; error: string }[]; warnings?: string[];
  nextCursor?: string; timedOut?: boolean; more?: boolean;
};

/** 多頁加總後給畫面看的結果 */
export type Totals = {
  pages: number; created: number; updated: number; skipped: number; comments: number; images: number; fetched: number; total?: number;
  problems: string[]; warnings: string[];
};

export const emptyTotals = (): Totals => ({ pages: 0, created: 0, updated: 0, skipped: 0, comments: 0, images: 0, fetched: 0, problems: [], warnings: [] });

const MAX_LISTED = 20;

/** 把一頁的結果加進總數(問題與警告各最多列 MAX_LISTED 筆) */
export function addPage(t: Totals, r: PageResult): Totals {
  const problems = [
    ...(r.errors ?? []).map((e) => `${e.link.split("/").pop() || e.link}:${e.error}`),
    ...(r.fetchErrors ?? []).map((e) => `${e.key}:${e.error}`),
  ];
  return {
    pages: t.pages + 1, created: t.created + (r.created ?? 0), updated: t.updated + (r.updated ?? 0), skipped: t.skipped + (r.skipped ?? 0),
    comments: t.comments + (r.comments ?? 0), images: t.images + (r.images ?? 0), fetched: t.fetched + (r.fetched ?? 0),
    total: r.total ?? t.total,
    problems: [...t.problems, ...problems].slice(0, MAX_LISTED), warnings: [...t.warnings, ...(r.warnings ?? [])].slice(0, MAX_LISTED),
  };
}

/** 下一頁要帶的游標:有 nextCursor 用它;逾時沒有游標(第一頁)= 同一個請求再來一次(cursor 不帶);沒有更多回 null */
export function nextRequest(r: PageResult): { cursor?: string } | null {
  if (r.nextCursor) return { cursor: r.nextCursor };
  return r.more || r.timedOut ? {} : null;
}

/** 輸入的網址和已存的算不算同一個(忽略大小寫、結尾的 /、有沒有 https://);不一樣的話後端會刪掉舊憑證,要重新輸入 token */
export const sameBase = (a: string, b: string): boolean => {
  const norm = (u: string) => u.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/browse\/.*$/, "").replace(/\/+$/, "");
  return norm(a) === norm(b);
};

/** 網址是 Jira Cloud(要用 email + API token);同後端 IsCloudURL */
export const isCloudURL = (u: string): boolean => /\.(atlassian\.net|jira\.com)(\/|$|:)/i.test(u.replace(/^https?:\/\//, ""));

/** 憑證的 method:token 帶「帳號:token」是 basic(Jira Cloud),否則是個人存取權杖 pat(Server / Data Center) */
export const credentialMethod = (token: string): "basic" | "pat" => (token.includes(":") ? "basic" : "pat");

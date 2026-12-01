// 粉絲專頁 → 核心 REST /api/orgs/{org}/integrations/facebook。
// 憑證是組織的各專頁 Page access token(核心 orgcreds 的 kind = facebook,秘密是 JSON {"pages":[{"id","token"}]};畫面只看狀態,
// 寫入走通用的 server/credentials.ts,種類見 index.ts)。專頁、貼文、成效 60 秒到 5 分鐘快取,上游限流或出錯時回舊資料(stale)。
// 發佈、取消排程與處理結果不明的發佈只有網頁登入的組織管理員(核心拒絕 omx_ token):這一層只負責「帶 confirm」——confirm 一定要由畫面在確認框之後明確傳 true,
// 其他值一律送 false,由核心拒絕(400);這裡不替使用者確認。
import { changed, client, get, post } from "../../server/client.ts";
import { pick, query, seg } from "../../server/args.ts";
import { credentialState, type OrgCredential } from "../../server/credentials.ts";
import { attempt } from "../../server/integrationShared.ts";
import { listQuery, paramQuery } from "../../server/query.ts";
import type { Draft, DraftList, FacebookView, InsightsRes, PagesRes, PostsRes, ResolveOutcome } from "./model.ts";

export const FB_CRED_KIND = "facebook";
/** Meta 應用程式(App ID 與 secret;使用 Meta 登入要用) */
export const FB_APP_CRED_KIND = "facebook_app";

const BASE = "/integrations/facebook";

/** 設定、憑證狀態、我是不是組織管理員(能改設定、發佈、排程、取消排程;真正的權限由核心判斷) */
export async function facebookView(): Promise<FacebookView> {
  const state = (kind: string) => credentialState(kind).catch((): OrgCredential => ({ kind, configured: false }));
  const [settings, credential, appCredential, admin, orgId] = await Promise.all([
    attempt(() => get(BASE + "/settings")),
    state(FB_CRED_KIND),
    state(FB_APP_CRED_KIND),
    client().isAdmin(),
    client().orgId(),
  ]);
  const login = admin ? (await attempt(() => get(BASE + "/connect"))).data ?? null : null;
  const st = settings.data ?? {};
  return {
    orgId,
    settings: { apiVersion: st.apiVersion ?? "", effectiveVersion: st.effectiveVersion ?? "", pages: Array.isArray(st.pages) ? st.pages : [] },
    credential, appCredential, login, canEdit: admin, canPublish: admin, configured: credential.configured, error: settings.error ?? null,
  };
}
export const facebookQuery = listQuery("facebook", facebookView);

// 讀取:refresh = 要伺服器向 Facebook 重新讀(後端節流)
const flag = (v: unknown) => (v ? "1" : "");
type Fresh = { refresh?: boolean };

export const fbPages = ({ refresh }: Fresh = {}) => get<PagesRes>(`${BASE}/pages${query({ refresh: flag(refresh) }, ["refresh"])}`);
export const fbPosts = ({ page, limit, insights, refresh }: Fresh & { page?: string; limit?: number; insights?: boolean }) =>
  get<PostsRes>(`${BASE}/posts${query({ page, limit, insights: insights === false ? "0" : "", refresh: flag(refresh) }, ["page", "limit", "insights", "refresh"])}`);
export const fbInsights = ({ page, period, days, refresh }: Fresh & { page?: string; period?: string; days?: number }) =>
  get<InsightsRes>(`${BASE}/insights${query({ page, period, days, refresh: flag(refresh) }, ["page", "period", "days", "refresh"])}`);
export const fbScheduled = ({ page, refresh }: Fresh & { page?: string }) =>
  get<PostsRes>(`${BASE}/scheduled${query({ page, refresh: flag(refresh) }, ["page", "refresh"])}`);

export const fbDrafts = (filter: { state?: string; page?: string; limit?: number }) => get<DraftList>(`${BASE}/drafts${query(filter, ["state", "page", "limit"])}`);
export const fbDraftsQuery = paramQuery("fbDrafts", fbDrafts);

// 寫入
export type DraftInput = { id?: string; version?: number; pageId: string; message?: string; link?: string; imageAttachment?: string; proposedTime?: string; source?: string };
/** 任何成員;帶 id 是修改(version 不符回 409) */
export const saveDraft = (d: DraftInput) => changed(post<Draft>(`${BASE}/drafts`, pick(d, ["id", "version", "pageId", "message", "link", "imageAttachment", "proposedTime", "source"])));
export const deleteDraft = (id: string) => changed(post(`${BASE}/drafts/${seg(id)}/delete`));

/** when 有給 = 排程,沒給 = 立即發佈 */
export const publishDraft = (id: string, input: { confirm: boolean; when?: string; version?: number }) =>
  changed(post(`${BASE}/drafts/${seg(id)}/publish`, { confirm: input.confirm === true, ...pick(input, ["when", "version"]) }));
export const resolveDraft = (id: string, input: { confirm: boolean; outcome: ResolveOutcome }) =>
  changed(post<Draft>(`${BASE}/drafts/${seg(id)}/resolve`, { confirm: input.confirm === true, ...pick(input, ["outcome"]) }));
export const cancelScheduled = (id: string, input: { confirm: boolean; page?: string }) =>
  changed(post(`${BASE}/scheduled/${seg(id)}/cancel`, { confirm: input.confirm === true, ...pick(input, ["page"]) }));

export const saveFacebookSettings = (input: { apiVersion: string; pages: { id: string; name: string }[] }) => changed(post(BASE + "/settings", pick(input, ["apiVersion", "pages"])));

/** 只拿授權頁網址(不改資料),畫面接著整頁導過去 */
export const startFacebookConnect = () => post<{ url: string }>(`${BASE}/connect`);
export const finishFacebookConnect = () => changed(post(`${BASE}/connect/finish`));

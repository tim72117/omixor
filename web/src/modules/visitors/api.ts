// 網站訪客 → 核心 REST /api/orgs/{org}/integrations/visitors(讀網站後台的統計)。
// 憑證是組織的網站後台管理員 token(核心 orgcreds 的 kind = visitors;畫面只看狀態,寫入走通用的 server/credentials.ts,種類見 index.ts)。
// 網址與名稱是組織設定:成員讀、組織管理員改(核心判斷)。統計 60 秒快取、重新整理每個組織至少隔 10 秒、上游限流或出錯時回舊資料(stale)。
import { changed, client, get, post } from "../../server/client.ts";
import { query } from "../../server/args.ts";
import { credentialState, type OrgCredential } from "../../server/credentials.ts";
import { attempt } from "../../server/integrationShared.ts";
import { listQuery } from "../../server/query.ts";

export const VISITORS_CRED_KIND = "visitors";

const BASE = "/integrations/visitors";

export type VisitorsSettings = { baseUrl: string; name: string };
export type VisitorsView = { settings: VisitorsSettings; credential: OrgCredential; canEdit: boolean; configured: boolean; error?: string | null };

/** 設定、憑證狀態、我能不能改(統計另外用 siteVisitors 讀,畫面自己控制範圍與更新) */
export async function visitorsView(): Promise<VisitorsView> {
  const [settings, credential, canEdit] = await Promise.all([
    attempt(() => get(BASE + "/settings")),
    credentialState(VISITORS_CRED_KIND).catch((): OrgCredential => ({ kind: VISITORS_CRED_KIND, configured: false })),
    client().isAdmin(),
  ]);
  const st = settings.data ?? {};
  return {
    settings: { baseUrl: st.baseUrl ?? "", name: st.name ?? "" },
    credential, canEdit, configured: !!st.baseUrl && credential.configured, error: settings.error ?? null,
  };
}
export const visitorsQuery = listQuery("visitors", visitorsView);

/** 統計(讀取;refresh = 要伺服器向網站重新讀) */
export const siteVisitors = (range: string, refresh = false) => get(`${BASE}/overview${query({ range, refresh: refresh ? "1" : "" }, ["range", "refresh"])}`);

export const saveVisitorsSettings = (st: VisitorsSettings) => changed(post(BASE + "/settings", { baseUrl: st.baseUrl, name: st.name }));

// 網站訪客(view visitors、action site_visitors / visitors_settings)→ 核心 REST /api/orgs/{org}/integrations/visitors(讀網站後台的統計)。
// 給 modules/visitors/index.ts(plugin)用,adapter.ts 經 modules/registry.ts 取得。
// 憑證是組織的網站後台管理員 token(核心 orgcreds 的 kind = visitors;畫面只看狀態,寫入走通用的 org_credential_*,見 index.ts 的 credentialKinds)。
// 網址與名稱是組織設定:成員讀、組織管理員改(核心判斷)。統計 60 秒快取、重新整理每個組織至少隔 10 秒、上游限流或出錯時回舊資料(stale)。
import type { Call } from "../../server/adapter.ts";
import { pick, query, type Args } from "../../server/args.ts";
import { credentialState, type OrgCredential } from "../../server/credentials.ts";
import { attempt } from "../../server/integrationShared.ts";

/** 會改資料的名稱(plugin 的 writes;site_visitors 是讀取,refresh 也是讀取,不列) */
export const VISITORS_WRITES = ["visitors_settings"];

export const VISITORS_CRED_KIND = "visitors";

const BASE = "/integrations/visitors";

/** view visitors:設定、憑證狀態、我能不能改(統計另外用 site_visitors 讀,畫面自己控制範圍與更新) */
export async function visitorsView(call: Call) {
  const [settings, credential, canEdit] = await Promise.all([
    attempt(() => call.get(BASE + "/settings")),
    credentialState(call, VISITORS_CRED_KIND).catch((): OrgCredential => ({ kind: VISITORS_CRED_KIND, configured: false })),
    call.isAdmin(),
  ]);
  const st = settings.data ?? {};
  return {
    settings: { baseUrl: st.baseUrl ?? "", name: st.name ?? "" },
    credential, canEdit, configured: !!st.baseUrl && credential.configured, error: settings.error ?? null,
  };
}

/** 不認得的名稱回 undefined */
export async function visitorsTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "site_visitors": return call.get(`${BASE}/overview${query({ range: args.range, refresh: args.refresh ? "1" : "" }, ["range", "refresh"])}`);
    case "visitors_settings": return call.post(BASE + "/settings", pick(args, ["baseUrl", "name"]));
  }
  return undefined;
}

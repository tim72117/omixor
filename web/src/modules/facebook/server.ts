// 粉絲專頁(view facebook、action fb_* / facebook_settings)→ 核心 REST /api/orgs/{org}/integrations/facebook。
// 給 modules/facebook/index.ts(plugin)用,adapter.ts 經 modules/registry.ts 取得。
// 憑證是組織的各專頁 Page access token(核心 orgcreds 的 kind = facebook,秘密是 JSON {"pages":[{"id","token"}]};畫面只看狀態,
// 寫入走通用的 org_credential_*,見 index.ts 的 credentialKinds)。專頁、貼文、成效 60 秒到 5 分鐘快取,上游限流或出錯時回舊資料(stale)。
// 發佈、取消排程與處理結果不明的發佈只有網頁登入的組織管理員(核心拒絕 omx_ token):這一層只負責「帶 confirm」——confirm 一定要由畫面在確認框之後明確傳 true(args.confirm === true),
// 沒傳就送 false,由核心拒絕(400);這裡不替使用者確認。
import type { Call } from "../../server/adapter.ts";
import { pick, query, seg, type Args } from "../../server/args.ts";
import { credentialState, type OrgCredential } from "../../server/credentials.ts";
import { attempt } from "../../server/integrationShared.ts";

/** 會改資料的名稱(plugin 的 writes;讀取的 fb_pages / fb_posts / fb_insights / fb_scheduled / fb_drafts 不列,refresh 也是讀取) */
export const FB_WRITES = ["facebook_settings", "facebook_connect_finish", "fb_draft_save", "fb_draft_delete", "fb_draft_publish", "fb_draft_resolve", "fb_scheduled_cancel"];

// facebook_connect_start 不改資料(只拿授權頁網址,畫面接著整頁導走),不列在 writes
export const FB_ACTIONS = [...FB_WRITES, "facebook_connect_start", "fb_pages", "fb_posts", "fb_insights", "fb_scheduled", "fb_drafts"];

export const FB_CRED_KIND = "facebook";
/** Meta 應用程式(App ID 與 secret;使用 Meta 登入要用) */
export const FB_APP_CRED_KIND = "facebook_app";

const BASE = "/integrations/facebook";

/** view facebook:設定、憑證狀態、我是不是組織管理員(能改設定、發佈、排程、取消排程;真正的權限由核心判斷) */
export async function facebookView(call: Call) {
  const state = (kind: string) => credentialState(call, kind).catch((): OrgCredential => ({ kind, configured: false }));
  const [settings, credential, appCredential, admin, orgId] = await Promise.all([
    attempt(() => call.get(BASE + "/settings")),
    state(FB_CRED_KIND),
    state(FB_APP_CRED_KIND),
    call.isAdmin(),
    call.orgId(),
  ]);
  const login = admin ? (await attempt(() => call.get(BASE + "/connect"))).data ?? null : null;
  const st = settings.data ?? {};
  return {
    orgId,
    settings: { apiVersion: st.apiVersion ?? "", effectiveVersion: st.effectiveVersion ?? "", pages: Array.isArray(st.pages) ? st.pages : [] },
    credential, appCredential, login, canEdit: admin, canPublish: admin, configured: credential.configured, error: settings.error ?? null,
  };
}

const flag = (v: unknown) => (v ? "1" : "");

/** 不認得的名稱回 undefined */
export async function facebookTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "fb_pages": return call.get(`${BASE}/pages${query({ refresh: flag(args.refresh) }, ["refresh"])}`);
    case "fb_posts":
      return call.get(`${BASE}/posts${query({ page: args.page, limit: args.limit, insights: args.insights === false ? "0" : "", refresh: flag(args.refresh) }, ["page", "limit", "insights", "refresh"])}`);
    case "fb_insights":
      return call.get(`${BASE}/insights${query({ page: args.page, period: args.period, days: args.days, refresh: flag(args.refresh) }, ["page", "period", "days", "refresh"])}`);
    case "fb_scheduled": return call.get(`${BASE}/scheduled${query({ page: args.page, refresh: flag(args.refresh) }, ["page", "refresh"])}`);
    case "fb_drafts":
      return args.id ? call.get(`${BASE}/drafts/${seg(args.id)}`) : call.get(`${BASE}/drafts${query(args, ["state", "page", "limit"])}`);
    case "fb_draft_save": return call.post(`${BASE}/drafts`, pick(args, ["id", "version", "pageId", "message", "link", "imageAttachment", "proposedTime", "source"]));
    case "fb_draft_delete": return call.post(`${BASE}/drafts/${seg(args.id)}/delete`);
    case "fb_draft_publish": return call.post(`${BASE}/drafts/${seg(args.id)}/publish`, { confirm: args.confirm === true, ...pick(args, ["when", "version"]) });
    case "fb_draft_resolve": return call.post(`${BASE}/drafts/${seg(args.id)}/resolve`, { confirm: args.confirm === true, ...pick(args, ["outcome"]) });
    case "fb_scheduled_cancel": return call.post(`${BASE}/scheduled/${seg(args.id)}/cancel`, { confirm: args.confirm === true, ...pick(args, ["page"]) });
    case "facebook_connect_start": return call.post(`${BASE}/connect`);
    case "facebook_connect_finish": return call.post(`${BASE}/connect/finish`);
    case "facebook_settings": return call.post(`${BASE}/settings`, pick(args, ["apiVersion", "pages"]));
  }
  return undefined;
}

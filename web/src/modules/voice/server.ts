// 旁白發佈(view voice / voice_jobs、action voice_*)→ 核心 REST /api/orgs/{org}/integrations/voice(core/modules/voice)。
// 給 modules/voice/index.ts(plugin)用,adapter.ts 經 modules/registry.ts 取得。
// 憑證是組織的網站後台管理員 token(核心 orgcreds 的 kind = voice;只用來發佈,畫面只看狀態,寫入走通用的 org_credential_*,見 index.ts 的 credentialKinds)。
// 設定(網址、bucket、是不是正式站)成員讀、組織管理員改;送出、取消、重試、移除、發佈都是組織管理員(核心判斷)。
// 發佈 action 一定要由畫面的確認框帶 confirm: true(沒帶就送 false,核心回 400);這裡不會自己補 true。
// 代理路由(agent/…)是本機程式用的,畫面不碰。
import type { Call } from "../../server/adapter.ts";
import { pick, query, seg, type Args } from "../../server/args.ts";
import { credentialState, type OrgCredential } from "../../server/credentials.ts";
import { attempt } from "../../server/integrationShared.ts";

/** 會改資料的名稱(plugin 的 writes;voice_job 是讀取,不列) */
export const VOICE_WRITES = ["voice_settings", "voice_submit", "voice_cancel", "voice_retry", "voice_discard", "voice_publish"];

export const VOICE_CRED_KIND = "voice";

const BASE = "/integrations/voice";

/** view voice:設定、憑證狀態、我能不能改 */
export async function voiceView(call: Call) {
  const [settings, credential, canEdit] = await Promise.all([
    attempt(() => call.get(BASE + "/settings")),
    credentialState(call, VOICE_CRED_KIND).catch((): OrgCredential => ({ kind: VOICE_CRED_KIND, configured: false })),
    call.isAdmin(),
  ]);
  const st = settings.data ?? {};
  return {
    settings: { baseUrl: st.baseUrl ?? "", bucket: st.bucket ?? "", isProduction: st.isProduction !== false },
    credential, canEdit, configured: !!st.baseUrl && credential.configured, error: settings.error ?? null,
  };
}

/** view voice_jobs:工作清單(沒有檔案內容;讀不到丟錯,畫面顯示原因) */
export async function voiceJobsView(call: Call) {
  const list = await call.get(BASE + "/jobs");
  return Array.isArray(list) ? list : [];
}

/** 不認得的名稱回 undefined */
export async function voiceTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "voice_job": return call.get(`${BASE}/jobs/${seg(args.id)}`);
    case "voice_jobs": return call.get(`${BASE}/jobs${query(args, ["state"])}`);
    case "voice_settings": return call.post(BASE + "/settings", pick(args, ["baseUrl", "bucket", "isProduction"]));
    case "voice_submit": return call.post(BASE + "/jobs", pick(args, ["kind", "script", "options"]));
    case "voice_cancel": return call.post(`${BASE}/jobs/${seg(args.id)}/cancel`, {});
    case "voice_retry": return call.post(`${BASE}/jobs/${seg(args.id)}/retry`, {});
    case "voice_discard": return call.post(`${BASE}/jobs/${seg(args.id)}/discard`, {});
    case "voice_publish": return call.post(`${BASE}/jobs/${seg(args.id)}/publish`, { confirm: args.confirm === true });
  }
  return undefined;
}

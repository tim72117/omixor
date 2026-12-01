// 旁白發佈 → 核心 REST /api/orgs/{org}/integrations/voice(core/modules/voice)。
// 憑證是組織的網站後台管理員 token(核心 orgcreds 的 kind = voice;只用來發佈,畫面只看狀態,寫入走通用的 server/credentials.ts,種類見 index.ts)。
// 設定(網址、bucket、是不是正式站)成員讀、組織管理員改;送出、取消、重試、移除、發佈都是組織管理員(核心判斷)。
// 發佈一定要由畫面的確認框帶 confirm: true(其他值送 false,核心回 400);這裡不會自己補 true。
// 代理路由(agent/…)是本機程式用的,畫面不碰。
import { changed, client, get, post } from "../../server/client.ts";
import { pick, seg } from "../../server/args.ts";
import { credentialState, type OrgCredential } from "../../server/credentials.ts";
import { attempt } from "../../server/integrationShared.ts";
import { listQuery, paramQuery } from "../../server/query.ts";
import type { Job, JobDetail, JobKind } from "./model.ts";

export const VOICE_CRED_KIND = "voice";

const BASE = "/integrations/voice";

export type VoiceSettings = { baseUrl: string; bucket: string; isProduction: boolean };
export type VoiceView = { settings: VoiceSettings; credential: OrgCredential; canEdit: boolean; configured: boolean; error?: string | null };

/** 設定、憑證狀態、我能不能改 */
export async function voiceView(): Promise<VoiceView> {
  const [settings, credential, canEdit] = await Promise.all([
    attempt(() => get(BASE + "/settings")),
    credentialState(VOICE_CRED_KIND).catch((): OrgCredential => ({ kind: VOICE_CRED_KIND, configured: false })),
    client().isAdmin(),
  ]);
  const st = settings.data ?? {};
  return {
    settings: { baseUrl: st.baseUrl ?? "", bucket: st.bucket ?? "", isProduction: st.isProduction !== false },
    credential, canEdit, configured: !!st.baseUrl && credential.configured, error: settings.error ?? null,
  };
}
export const voiceQuery = listQuery("voice", voiceView);

/** 工作清單(沒有檔案內容;讀不到丟錯,畫面顯示原因) */
export async function voiceJobs(): Promise<Job[]> {
  const list = await get(BASE + "/jobs");
  return Array.isArray(list) ? list : [];
}
export const voiceJobsQuery = listQuery("voiceJobs", voiceJobs);

export const voiceJob = (id: string) => get<JobDetail>(`${BASE}/jobs/${seg(id)}`);
/** rev(工作的更新時間)只放進 key:工作有變就重讀詳情 */
export const voiceJobQuery = paramQuery("voiceJob", (a: { id: string; rev: string }) => voiceJob(a.id));

export const saveVoiceSettings = (st: VoiceSettings) => changed(post(BASE + "/settings", pick(st, ["baseUrl", "bucket", "isProduction"])));
export const submitVoiceJob = (input: { kind: JobKind; script: string; options?: Record<string, unknown> }) => changed(post(BASE + "/jobs", pick(input, ["kind", "script", "options"])));

const job = (id: string, rest: string, body: unknown = {}) => changed(post(`${BASE}/jobs/${seg(id)}/${rest}`, body));
export const cancelVoiceJob = (id: string) => job(id, "cancel");
export const retryVoiceJob = (id: string) => job(id, "retry");
export const discardVoiceJob = (id: string) => job(id, "discard");
export const publishVoiceJob = (id: string, confirm: boolean) => job(id, "publish", { confirm: confirm === true });

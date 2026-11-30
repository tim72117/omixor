// GCP(view gcp、gcp_*)→ 核心 REST /api/orgs/{org}/integrations/gcp(Cloud Run、Logging、Monitoring,唯讀)。給 modules/gcp/index.ts(plugin)用,adapter.ts 經 modules/registry.ts 取得。
// 憑證是組織的服務帳戶金鑰(畫面只看狀態,見 credentials.ts),或伺服器的 ADC(auth = adc,不需要組織憑證)。
// 專案、區域與追蹤的服務、Job 是組織設定:成員讀、組織管理員改(核心判斷;ADC 時專案要在伺服器的允許清單)。
// 核心回狀態代碼(Execution 的 status 等)與時間,畫面的元件自己算顯示文字,這裡不轉。限流時內容是舊的(stale、rateLimited)。
import type { Call } from "../../server/adapter.ts";
import { pick, query, type Args } from "../../server/args.ts";
import { credentialStates, type OrgCredential } from "../../server/credentials.ts";
import { attempt, refreshQuery, snapshotError } from "../../server/integrationShared.ts";

/** 會改資料的名稱(plugin 的 writes;refresh 是讀取,不列) */
export const GCP_WRITES = ["gcp_settings"];

const BASE = "/integrations/gcp";

type Options = { refresh?: boolean; cred?: OrgCredential };

/** 沒有組織憑證時,用伺服器身分(ADC)的顯示名稱 */
const SERVER_IDENTITY = "伺服器的 Cloud Run 執行身分";

/** view gcp。設定好專案與區域、有憑證(或 ADC)才讀 overview;讀不到放進 snapshot.error */
export async function gcpView(call: Call, { refresh = false, cred }: Options = {}) {
  const [settings, credential, canEdit] = await Promise.all([attempt(() => call.get(BASE + "/settings")), cred ?? credentialStates(call).then((s) => s.gcp), call.isAdmin()]);
  const st = settings.data ?? {};
  const adc = st.auth === "adc";
  const configured = !!st.project && !!st.region;
  const loggedIn = credential.configured || adc;
  const ov = configured && loggedIn ? await attempt(() => call.get(`${BASE}/overview${refreshQuery(refresh)}`)) : {};
  return {
    settings: { project: st.project ?? "", region: st.region ?? "", services: st.services ?? [], jobs: st.jobs ?? [], connection: "" },
    snapshot: {
      services: ov.data?.services ?? [], jobs: ov.data?.jobs ?? [], fetchedAt: ov.data?.fetchedAt ?? null, busy: false,
      error: (settings.error ?? snapshotError("GCP", ov)) || null,
    },
    connection: null, loggedIn, configured, state: loggedIn ? { account: credential.account || (adc ? SERVER_IDENTITY : undefined) } : null,
    auth: st.auth ?? "", allowedProjects: st.allowedProjects ?? [], orgCredential: credential, canEdit,
  };
}

/** 不認得的名稱回 undefined */
export async function gcpTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "gcp_refresh": return gcpView(call, { refresh: true });
    case "gcp_revisions": return call.get(`${BASE}/revisions${query(args, ["service"])}`);
    case "gcp_executions": return call.get(`${BASE}/executions${query(args, ["job"])}`);
    case "gcp_logs": return call.get(`${BASE}/logs${query(args, ["service", "job", "severity", "hours", "limit", "contains"])}`);
    case "gcp_metrics": return call.get(`${BASE}/metrics${query(args, ["service", "hours"])}`);
    case "gcp_settings": return call.post(BASE + "/settings", pick(args, ["project", "region", "services", "jobs"]));
  }
  return undefined;
}

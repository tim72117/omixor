// GCP → 核心 REST /api/orgs/{org}/integrations/gcp(Cloud Run、Logging、Monitoring,唯讀)。
// 憑證是組織的服務帳戶金鑰(畫面只看狀態,見 server/credentials.ts),或伺服器的 ADC(auth = adc,不需要組織憑證)。
// 專案、區域與追蹤的服務、Job 是組織設定:成員讀、組織管理員改(核心判斷;ADC 時專案要在伺服器的允許清單)。
// 核心回狀態代碼(Execution 的 status 等)與時間,畫面的元件自己算顯示文字,這裡不轉。限流時內容是舊的(stale、rateLimited)。
import { changed, client, get, post, refreshed } from "../../server/client.ts";
import { pick, query } from "../../server/args.ts";
import { withConnect, type ConnectView } from "../../server/connect.ts";
import { credentialStates, type OrgCredential } from "../../server/credentials.ts";
import { attempt, refreshQuery, snapshotError } from "../../server/integrationShared.ts";
import { listQuery } from "../../server/query.ts";

export type GCPSettings = { project: string; region: string; services: string[]; jobs: string[] };
export type GCPService = { id: string; url: string; ready: boolean; state: string; message: string; latestReady: string; latestCreated: string; image: string; maxInstances: number; updatedAt?: string | null; lastModifier: string; traffic: { revision: string; percent: number; tag: string }[] };
export type GCPRevision = { id: string; createdAt?: string | null; image: string; ready: boolean; message: string };
export type GCPExecution = { id: string; createdAt?: string | null; startedAt?: string | null; completedAt?: string | null; succeeded: number; failed: number; running: number; cancelled: number; tasks: number; message: string };
export type GCPJob = { id: string; latest?: GCPExecution | null; executions: GCPExecution[] };
export type GCPLogEntry = { id: string; timestamp?: string | null; severity: string; text: string; resource: string; revision: string; httpStatus?: number | null; method: string; requestUrl: string; latency: string };
export type GCPPoint = { time: string; series: string; value: number };
export type GCPMetrics = { hours: number; requests: GCPPoint[]; latencyP95: GCPPoint[]; instances: GCPPoint[] };

export type GCPData = {
  settings: GCPSettings;
  snapshot: { services: GCPService[]; jobs: GCPJob[]; fetchedAt: string | null; error: string | null };
  loggedIn: boolean; configured: boolean;
  /** 目前用哪個身分讀(沒有可用的是 null) */
  account: string | null;
  /** 用哪種憑證(adc = 伺服器的身分)、ADC 允許的專案 */
  auth: string; allowedProjects: string[];
  orgCredential: OrgCredential; canEdit: boolean;
};
export type GCPView = GCPData & ConnectView;

const BASE = "/integrations/gcp";

/** 沒有組織憑證時,用伺服器身分(ADC)的顯示名稱 */
const SERVER_IDENTITY = "伺服器的 Cloud Run 執行身分";

/** 設定好專案與區域、有憑證(或 ADC)才讀 overview;讀不到放進 snapshot.error */
export async function gcpData(refresh = false): Promise<GCPData> {
  const [settings, credential, canEdit] = await Promise.all([attempt(() => get(BASE + "/settings")), credentialStates().then((s) => s.gcp), client().isAdmin()]);
  const st = settings.data ?? {};
  const adc = st.auth === "adc";
  const configured = !!st.project && !!st.region;
  const loggedIn = credential.configured || adc;
  const ov = configured && loggedIn ? await attempt(() => get(`${BASE}/overview${refreshQuery(refresh)}`)) : {};
  return {
    settings: { project: st.project ?? "", region: st.region ?? "", services: st.services ?? [], jobs: st.jobs ?? [] },
    snapshot: {
      services: ov.data?.services ?? [], jobs: ov.data?.jobs ?? [], fetchedAt: ov.data?.fetchedAt ?? null,
      error: (settings.error ?? snapshotError("GCP", ov)) || null,
    },
    loggedIn, configured, account: loggedIn ? credential.account || (adc ? SERVER_IDENTITY : null) : null,
    auth: st.auth ?? "", allowedProjects: st.allowedProjects ?? [], orgCredential: credential, canEdit,
  };
}
export const gcpQuery = listQuery("gcp", () => withConnect("gcp", gcpData()));

/** 要伺服器向 GCP 重新讀,讀到後畫面重讀(server/client.ts 的 refreshed) */
export const refreshGcp = () => refreshed(gcpData(true));

export const gcpRevisions = (service: string) => get<GCPRevision[]>(`${BASE}/revisions${query({ service }, ["service"])}`);
export const gcpExecutions = (job: string) => get<GCPExecution[]>(`${BASE}/executions${query({ job }, ["job"])}`);
export type LogFilter = { service?: string; job?: string; severity?: string; hours?: number; limit?: number; contains?: string };
export const gcpLogs = (filter: LogFilter) => get<GCPLogEntry[]>(`${BASE}/logs${query(filter, ["service", "job", "severity", "hours", "limit", "contains"])}`);
export const gcpMetrics = (service: string, hours: number) => get<GCPMetrics>(`${BASE}/metrics${query({ service, hours }, ["service", "hours"])}`);

export const saveGcpSettings = (st: GCPSettings) => changed(post(BASE + "/settings", pick(st, ["project", "region", "services", "jobs"])));

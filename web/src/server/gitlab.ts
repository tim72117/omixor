// GitLab(view gitlab、gitlab_*)→ 核心 REST /api/orgs/{org}/integrations/gitlab。給 adapter.ts 用。
// 同 github.ts:憑證是組織的(畫面只看狀態);伺服器網址與追蹤的專案是組織設定,成員讀、組織管理員改(核心判斷)。
// 不提供連線登入、CA 憑證檔與不驗證憑證(核心只信任伺服器設定的 CA;畫面沒有這些選項)與匯入(import)。
// 核心回原始 status 與 source:中文標籤與 isRunning、isFailure 在這裡補(lib/ciStatus.ts),元件照 console 的形狀用。
import type { Call } from "./adapter.ts";
import { query, seg, type Args } from "./args.ts";
import { credentialStates, type OrgCredential } from "./credentials.ts";
import { attempt, refreshQuery, snapshotError } from "./integrationShared.ts";
import { glRunning, glSourceLabel, glStatusLabel } from "../lib/ciStatus.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES;refresh 是讀取,不列) */
export const GITLAB_WRITES = ["gitlab_settings", "gitlab_add_project", "gitlab_remove_project"];

const BASE = "/integrations/gitlab";

const pipeline = (p: any) => ({
  ...p, statusLabel: glStatusLabel(p.status), sourceLabel: glSourceLabel(p.source), isRunning: glRunning(p.status), isFailure: p.status === "failed",
});
const job = (j: any) => ({ ...j, statusLabel: glStatusLabel(j.status), isFailure: j.status === "failed" && !j.allowFailure });
const mr = (m: any) => (m.pipeline ? { ...m, pipelineLabel: glStatusLabel(m.pipeline.status) } : m);

type Options = { refresh?: boolean; cred?: OrgCredential };

/** view gitlab。有網址、憑證且有追蹤的專案才讀 overview;讀不到放進 snapshot.error */
export async function gitlabView(call: Call, { refresh = false, cred }: Options = {}) {
  const [settings, credential, canEdit] = await Promise.all([attempt(() => call.get(BASE)), cred ?? credentialStates(call).then((s) => s.gitlab), call.isAdmin()]);
  const baseURL: string = settings.data?.baseUrl ?? "";
  const projects: string[] = settings.data?.projects ?? [];
  const loggedIn = baseURL !== "" && credential.configured;
  const ov = loggedIn && projects.length ? await attempt(() => call.get(`${BASE}/overview${refreshQuery(refresh)}`)) : {};
  return {
    settings: { projects, connection: "" },
    snapshot: {
      projects: ov.data?.projects ?? [], mrs: (ov.data?.mrs ?? []).map(mr), pipelines: (ov.data?.pipelines ?? []).map(pipeline),
      fetchedAt: ov.data?.fetchedAt ?? null, busy: false, errors: ov.data?.errors ?? {}, error: snapshotError("GitLab", ov) ?? null,
    },
    connection: null, loggedIn, state: null, configured: baseURL !== "",
    baseURL, caCert: "", insecure: false, callback: "", scopes: "", applicationsURL: "", tokenURL: "",
    orgCredential: credential, canEdit, ...(settings.error ? { settingsError: settings.error } : {}),
  };
}

/** 不認得的名稱回 undefined */
export async function gitlabTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "gitlab_refresh": return gitlabView(call, { refresh: true });
    case "gitlab_jobs": {
      const r = await call.get(`${BASE}/pipelines/${seg(args.pipeline)}/jobs${query(args, ["project"])}`);
      return { jobs: (r?.jobs ?? []).map(job), stages: r?.stages ?? [] };
    }
    case "gitlab_job_log": return call.get(`${BASE}/jobs/${seg(args.job)}/log${query(args, ["project", "lines"])}`);
    case "gitlab_mr": return call.get(`${BASE}/mr${query(args, ["project", "iid"])}`);
    // 只送網址:CA 憑證檔與不驗證憑證沒有這個後端
    case "gitlab_settings": return call.post(BASE, { baseUrl: args.baseURL });
    case "gitlab_add_project": return call.post(BASE, { add: [args.project] });
    case "gitlab_remove_project": return call.post(BASE, { remove: [args.project] });
  }
  return undefined;
}

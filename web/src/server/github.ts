// GitHub(view github、github_*)→ 核心 REST /api/orgs/{org}/integrations/github。給 adapter.ts 用。
// 讀 PR 與 Actions 用組織的 GitHub 憑證(核心加密存放,畫面只看得到狀態,見 credentials.ts);追蹤的 repo 是組織設定:
// 看是組織成員,改要組織管理員(核心判斷,成員得 403)。不提供連線登入(github_ensure_connection、connection_*)與匯入(import)。
// view 的形狀同 console 的 view github(元件共用),加上 orgCredential(憑證狀態)與 canEdit。
import type { Call } from "./adapter.ts";
import { query, seg, type Args } from "./args.ts";
import { credentialStates, type OrgCredential } from "./credentials.ts";
import { attempt, refreshQuery, snapshotError } from "./integrationShared.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES;refresh 是讀取,不列) */
export const GITHUB_WRITES = ["github_add_repo", "github_remove_repo"];

const BASE = "/integrations/github";

type Options = { refresh?: boolean; cred?: OrgCredential };

/** view github。有憑證且有追蹤的 repo 才讀 overview;讀不到(限流、憑證被拒)放進 snapshot.error,不整個失敗 */
export async function githubView(call: Call, { refresh = false, cred }: Options = {}) {
  const [settings, credential, canEdit] = await Promise.all([attempt(() => call.get(BASE)), cred ?? credentialStates(call).then((s) => s.github), call.isAdmin()]);
  const repos: string[] = settings.data?.repos ?? [];
  const ov = credential.configured && repos.length ? await attempt(() => call.get(`${BASE}/overview${refreshQuery(refresh)}`)) : {};
  const reports: any[] = ov.data?.repos ?? [];
  const errors: Record<string, string> = {};
  for (const r of reports) if (r.error) errors[r.repo] = r.error;
  return {
    settings: { repos, connection: "" },
    snapshot: {
      repos: reports.map((r) => r.info).filter(Boolean),
      pulls: reports.flatMap((r) => r.openPulls ?? []), runs: reports.flatMap((r) => r.recentRuns ?? []),
      fetchedAt: ov.data?.fetchedAt ?? null, busy: false, errors, error: snapshotError("GitHub", ov) ?? null,
    },
    connection: null, loggedIn: credential.configured, state: null,
    orgCredential: credential, canEdit, ...(settings.error ? { settingsError: settings.error } : {}),
  };
}

/** 不認得的名稱回 undefined */
export async function githubTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "github_refresh": return githubView(call, { refresh: true });
    case "github_jobs": return call.get(`${BASE}/runs/${seg(args.run)}/jobs${query(args, ["repo"])}`);
    // 元件收字串(或 {text}):只給紀錄的最後幾行
    case "github_job_log": return (await call.get(`${BASE}/jobs/${seg(args.job)}/log${query(args, ["repo", "lines"])}`))?.tail ?? "";
    case "github_pull": return call.get(`${BASE}/pull${query(args, ["repo", "number"])}`);
    case "github_add_repo": return call.post(BASE, { add: [args.repo] });
    case "github_remove_repo": return call.post(BASE, { remove: [args.repo] });
  }
  return undefined;
}

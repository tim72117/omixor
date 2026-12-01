// GitHub → 核心 REST /api/orgs/{org}/integrations/github。
// 讀 PR 與 Actions 用組織的 GitHub 憑證(核心加密存放,畫面只看得到狀態,見 credentials.ts);追蹤的 repo 是組織設定:
// 看是組織成員,改要組織管理員(核心判斷,成員得 403)。不提供連線登入與匯入。
import { changed, client, get, post, refreshed } from "./client.ts";
import { query, seg } from "./args.ts";
import { withConnect } from "./connect.ts";
import { credentialStates, type OrgCredential } from "./credentials.ts";
import { attempt, refreshQuery, snapshotError } from "./integrationShared.ts";
import { listQuery } from "./query.ts";

export type GHChecks = { total: number; success: number; failure: number; pending: number; skipped: number };
export type GHPull = { repo: string; number: number; title: string; author: string; branch: string; base: string; draft: boolean; labels: string[]; reviewers: string[]; headSHA: string; createdAt?: string; updatedAt?: string; url: string; checks?: GHChecks | null };
export type GHRun = { id: number; repo: string; workflow: string; title: string; branch: string; event: string; status: string; conclusion?: string | null; sha: string; actor: string; runNumber: number; attempt: number; createdAt?: string; startedAt?: string; updatedAt?: string; url: string };
export type GHStep = { number: number; name: string; status: string; conclusion?: string | null };
export type GHJob = { id: number; name: string; status: string; conclusion?: string | null; startedAt?: string; completedAt?: string; url: string; steps: GHStep[] };
export type GHFile = { filename: string; status: string; additions: number; deletions: number };
export type GHPullDetail = { pull: GHPull; body: string; additions: number; deletions: number; changedFiles: number; mergeableState: string; files: GHFile[] };

/** 組織追蹤的 repo 與它們的概況,加上憑證狀態與我能不能改組織設定 */
export type GitHubView = {
  settings: { repos: string[] };
  snapshot: { repos: any[]; pulls: GHPull[]; runs: GHRun[]; fetchedAt: string | null; errors: Record<string, string>; error: string | null };
  loggedIn: boolean;
  /** 讀組織設定的錯誤 */
  settingsError?: string;
  orgCredential: OrgCredential;
  canEdit: boolean;
};

const BASE = "/integrations/github";

type Options = { refresh?: boolean; cred?: OrgCredential };

/** 有憑證且有追蹤的 repo 才讀 overview;讀不到(限流、憑證被拒)放進 snapshot.error,不整個失敗 */
export async function githubView({ refresh = false, cred }: Options = {}): Promise<GitHubView> {
  const [settings, credential, canEdit] = await Promise.all([attempt(() => get(BASE)), cred ?? credentialStates().then((s) => s.github), client().isAdmin()]);
  const repos: string[] = settings.data?.repos ?? [];
  const ov = credential.configured && repos.length ? await attempt(() => get(`${BASE}/overview${refreshQuery(refresh)}`)) : {};
  const reports: any[] = ov.data?.repos ?? [];
  const errors: Record<string, string> = {};
  for (const r of reports) if (r.error) errors[r.repo] = r.error;
  return {
    settings: { repos },
    snapshot: {
      repos: reports.map((r) => r.info).filter(Boolean),
      pulls: reports.flatMap((r) => r.openPulls ?? []), runs: reports.flatMap((r) => r.recentRuns ?? []),
      fetchedAt: ov.data?.fetchedAt ?? null, errors, error: snapshotError("GitHub", ov) ?? null,
    },
    loggedIn: credential.configured, orgCredential: credential, canEdit,
    ...(settings.error ? { settingsError: settings.error } : {}),
  };
}
export const githubQuery = listQuery("github", () => withConnect("github", githubView()));

/** 要伺服器向 GitHub 重新讀,讀到後畫面重讀(server/client.ts 的 refreshed) */
export const refreshGithub = () => refreshed(githubView({ refresh: true }));

export const githubJobs = (repo: string, run: number) => get<GHJob[]>(`${BASE}/runs/${seg(run)}/jobs${query({ repo }, ["repo"])}`);
/** 紀錄的最後幾行 */
export const githubJobLog = async (repo: string, job: number): Promise<string> => (await get(`${BASE}/jobs/${seg(job)}/log${query({ repo }, ["repo"])}`))?.tail ?? "";
export const githubPull = (repo: string, number: number) => get<GHPullDetail>(`${BASE}/pull${query({ repo, number }, ["repo", "number"])}`);

export const addGithubRepo = (repo: string) => changed(post(BASE, { add: [repo] }));
export const removeGithubRepo = (repo: string) => changed(post(BASE, { remove: [repo] }));

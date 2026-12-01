// GitLab → 核心 REST /api/orgs/{org}/integrations/gitlab。
// 同 github.ts:憑證是組織的(畫面只看狀態);伺服器網址與追蹤的專案是組織設定,成員讀、組織管理員改(核心判斷)。
// 不提供連線登入、CA 憑證檔與不驗證憑證(核心只信任伺服器設定的 CA;畫面沒有這些選項)與匯入。
// 核心回原始 status 與 source:中文標籤與 isRunning、isFailure 在這裡補(lib/ciStatus.ts)。
import { changed, client, get, post, refreshed } from "./client.ts";
import { query, seg } from "./args.ts";
import { withConnect } from "./connect.ts";
import { credentialStates, type OrgCredential } from "./credentials.ts";
import { attempt, refreshQuery, snapshotError } from "./integrationShared.ts";
import { listQuery } from "./query.ts";
import { glRunning, glSourceLabel, glStatusLabel } from "../lib/ciStatus.ts";

export type GLProject = { id: number; key: string; name: string; path: string; description: string; defaultBranch: string; url: string; visibility: string; lastActivityAt?: string };
export type GLApproval = { approved: boolean; required: number; left: number; approvedBy: string[] };
export type GLMR = {
  project: string; id: number; iid: number; title: string; author: string; authorName: string; sourceBranch: string; targetBranch: string;
  draft: boolean; labels: string[]; reviewers: string[]; createdAt?: string; updatedAt?: string; url: string; sha: string;
  mergeStatus: string; hasConflicts: boolean; pipeline?: { id: number; status: string; url: string } | null; approval?: GLApproval | null;
};
export type GLPipeline = {
  project: string; id: number; iid: number; status: string; statusLabel: string; ref: string; sha: string; source: string; sourceLabel: string;
  user: string; userName: string; createdAt?: string; updatedAt?: string; startedAt?: string; finishedAt?: string; duration?: number; url: string;
  isRunning: boolean; isFailure: boolean;
};
export type GLJob = { id: number; name: string; stage: string; status: string; statusLabel: string; duration?: number; url: string; allowFailure: boolean; failureReason: string; isFailure: boolean };
export type GLFile = { oldPath: string; newPath: string; status: string; additions: number; deletions: number };
export type GLMRDetail = { mr: GLMR; description: string; changesCount: string; additions: number; deletions: number; files: GLFile[] };

export type GitLabView = {
  settings: { projects: string[] };
  snapshot: { projects: GLProject[]; mrs: GLMR[]; pipelines: GLPipeline[]; fetchedAt: string | null; errors: Record<string, string>; error: string | null };
  loggedIn: boolean;
  /** 組織設定了伺服器網址 */
  configured: boolean;
  baseURL: string;
  /** 讀組織設定的錯誤 */
  settingsError?: string;
  orgCredential: OrgCredential;
  canEdit: boolean;
};

const BASE = "/integrations/gitlab";

const pipeline = (p: any): GLPipeline => ({
  ...p, statusLabel: glStatusLabel(p.status), sourceLabel: glSourceLabel(p.source), isRunning: glRunning(p.status), isFailure: p.status === "failed",
});
const job = (j: any): GLJob => ({ ...j, statusLabel: glStatusLabel(j.status), isFailure: j.status === "failed" && !j.allowFailure });
const mr = (m: any) => (m.pipeline ? { ...m, pipelineLabel: glStatusLabel(m.pipeline.status) } : m);

type Options = { refresh?: boolean; cred?: OrgCredential };

/** 有網址、憑證且有追蹤的專案才讀 overview;讀不到放進 snapshot.error */
export async function gitlabView({ refresh = false, cred }: Options = {}): Promise<GitLabView> {
  const [settings, credential, canEdit] = await Promise.all([attempt(() => get(BASE)), cred ?? credentialStates().then((s) => s.gitlab), client().isAdmin()]);
  const baseURL: string = settings.data?.baseUrl ?? "";
  const projects: string[] = settings.data?.projects ?? [];
  const loggedIn = baseURL !== "" && credential.configured;
  const ov = loggedIn && projects.length ? await attempt(() => get(`${BASE}/overview${refreshQuery(refresh)}`)) : {};
  return {
    settings: { projects },
    snapshot: {
      projects: ov.data?.projects ?? [], mrs: (ov.data?.mrs ?? []).map(mr), pipelines: (ov.data?.pipelines ?? []).map(pipeline),
      fetchedAt: ov.data?.fetchedAt ?? null, errors: ov.data?.errors ?? {}, error: snapshotError("GitLab", ov) ?? null,
    },
    loggedIn, configured: baseURL !== "", baseURL, orgCredential: credential, canEdit,
    ...(settings.error ? { settingsError: settings.error } : {}),
  };
}
export const gitlabQuery = listQuery("gitlab", () => withConnect("gitlab", gitlabView()));

/** 要伺服器向 GitLab 重新讀,讀到後畫面重讀(server/client.ts 的 refreshed) */
export const refreshGitlab = () => refreshed(gitlabView({ refresh: true }));

export async function gitlabJobs(project: string, pipelineId: number): Promise<{ jobs: GLJob[]; stages: string[] }> {
  const r = await get(`${BASE}/pipelines/${seg(pipelineId)}/jobs${query({ project }, ["project"])}`);
  return { jobs: (r?.jobs ?? []).map(job), stages: r?.stages ?? [] };
}
export const gitlabJobLog = (project: string, jobId: number, lines: number) =>
  get<{ tail: string }>(`${BASE}/jobs/${seg(jobId)}/log${query({ project, lines }, ["project", "lines"])}`);
export const gitlabMR = (project: string, iid: number) => get<GLMRDetail>(`${BASE}/mr${query({ project, iid }, ["project", "iid"])}`);

/** 只送網址:CA 憑證檔與不驗證憑證沒有這個後端 */
export const saveGitlabURL = (baseURL: string) => changed(post(BASE, { baseUrl: baseURL }));
export const addGitlabProject = (project: string) => changed(post(BASE, { add: [project] }));
export const removeGitlabProject = (project: string) => changed(post(BASE, { remove: [project] }));

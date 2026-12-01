// 開發進度 › Repositories:GitHub repo 與 GitLab 專案合成一張清單。資料用 github.ts、gitlab.ts 的整理,不另外讀一次。
import { credentialStates } from "./credentials.ts";
import { githubView, type GitHubView } from "./github.ts";
import { gitlabView, type GitLabView } from "./gitlab.ts";
import { refreshed } from "./client.ts";
import { listQuery } from "./query.ts";
import { ghBuildState, ghRunning, ghStateLabel, glBuildState, glStatusLabel } from "../lib/ciStatus.ts";

export type Platform = "github" | "gitlab";
export type BuildState = "success" | "failure" | "running" | "canceled" | "other";
export type CodeRepoBuild = { id: number; state: BuildState; status: string; label: string; title: string; branch: string; sha: string; url: string; at?: string };
export type CodeRepo = {
  platform: Platform; key: string; name: string; description: string; url: string; defaultBranch: string; visibility: string;
  loaded: boolean; error?: string; openPulls: number; failingPulls: number; failedRuns: number; lastBuild: CodeRepoBuild | null; activityAt?: string;
};
export type CodePlatform = { configured: boolean; loggedIn: boolean; account?: string; error?: string; settingsError?: string; fetchedAt?: string; tracked: number; baseURL?: string };
export type CodeReposView = { github: CodePlatform; gitlab: CodePlatform; repos: CodeRepo[] };

/** 一個平台的連線狀態(組織憑證 + 組織設定) */
const platformOf = (v: GitHubView | GitLabView, tracked: number, extra: Partial<CodePlatform> = {}): CodePlatform => ({
  configured: v.orgCredential.configured, loggedIn: v.loggedIn, account: v.orgCredential.account, error: v.snapshot.error ?? undefined,
  settingsError: v.settingsError, fetchedAt: v.snapshot.fetchedAt ?? undefined, tracked, ...extra,
});

const baseRow = { description: "", defaultBranch: "", visibility: "", loaded: false, openPulls: 0, failingPulls: 0, failedRuns: 0, lastBuild: null as CodeRepoBuild | null };

function githubRows(gh: GitHubView): CodeRepo[] {
  const infos = new Map<string, any>((gh.snapshot.repos as any[]).map((r) => [String(r.id).toLowerCase(), r]));
  return gh.settings.repos.map((key) => {
    const info = infos.get(key.toLowerCase());
    const pulls = (gh.snapshot.pulls as any[]).filter((p) => p.repo === key);
    // 執行紀錄已依建立時間新到舊:第一個在預設分支上的就是最近一次
    const runs = (gh.snapshot.runs as any[]).filter((r) => r.repo === key);
    const branch: string = info?.defaultBranch ?? "";
    const last = branch ? runs.find((r) => r.branch === branch) : undefined;
    return {
      ...baseRow, platform: "github", key, name: key, url: info?.url || "https://github.com/" + key, error: gh.snapshot.errors[key],
      ...(info ? { loaded: true, description: info.description, defaultBranch: branch, visibility: info.isPrivate ? "private" : "public", activityAt: info.pushedAt } : {}),
      openPulls: pulls.length, failingPulls: pulls.filter((p) => (p.checks?.failure ?? 0) > 0).length,
      failedRuns: runs.filter((r) => ghBuildState(r.status, r.conclusion) === "failure").length,
      lastBuild: !last ? null : {
        id: last.id, state: ghBuildState(last.status, last.conclusion), status: (!ghRunning(last.status) && last.conclusion) || last.status,
        label: ghStateLabel(last.status, last.conclusion), title: last.workflow, branch: last.branch, sha: last.sha, url: last.url, at: last.createdAt,
      },
    };
  });
}

function gitlabRows(gl: GitLabView): CodeRepo[] {
  const known = new Map<string, any>((gl.snapshot.projects as any[]).map((p) => [p.key, p]));
  return gl.settings.projects.map((key) => {
    const p = known.get(key);
    const mrs = (gl.snapshot.mrs as any[]).filter((m) => m.project === key);
    const pipelines = (gl.snapshot.pipelines as any[]).filter((x) => x.project === key);
    const branch: string = p?.defaultBranch ?? "";
    const last = branch ? pipelines.find((x) => x.ref === branch) : undefined;
    return {
      ...baseRow, platform: "gitlab", key, name: p?.path || key, url: p?.url ?? "", error: (gl.snapshot.errors as Record<string, string>)[key],
      ...(p ? { loaded: true, description: p.description, defaultBranch: branch, visibility: p.visibility, activityAt: p.lastActivityAt } : {}),
      openPulls: mrs.length, failingPulls: mrs.filter((m) => m.pipeline?.status === "failed").length,
      failedRuns: pipelines.filter((x) => x.status === "failed").length,
      lastBuild: !last ? null : {
        id: last.id, state: glBuildState(last.status), status: last.status, label: glStatusLabel(last.status),
        title: "Pipeline #" + (last.iid || last.id), branch: last.ref, sha: last.sha, url: last.url, at: last.createdAt,
      },
    };
  });
}

/** 兩個平台的資料合成一張清單:GitHub 在前、GitLab 在後,各自照追蹤清單的順序 */
export function mergeCodeRepos(gh: GitHubView, gl: GitLabView): CodeReposView {
  return {
    github: platformOf(gh, gh.settings.repos.length),
    // GitLab 還要有伺服器網址才算設定好
    gitlab: platformOf(gl, gl.settings.projects.length, { configured: gl.configured, baseURL: gl.baseURL || undefined }),
    repos: [...githubRows(gh), ...gitlabRows(gl)],
  };
}

/** refresh = 兩個平台都要伺服器重新讀 */
export async function codeRepos(refresh = false): Promise<CodeReposView> {
  const cred = await credentialStates();
  const [gh, gl] = await Promise.all([githubView({ refresh, cred: cred.github }), gitlabView({ refresh, cred: cred.gitlab })]);
  return mergeCodeRepos(gh, gl);
}
export const codeReposQuery = listQuery("codeRepos", () => codeRepos());
/** 兩邊都讀到後畫面重讀一次 */
export const refreshCodeRepos = () => refreshed(codeRepos(true));

// 開發進度 › Repositories(view code_repos、action code_repos_refresh):GitHub repo 與 GitLab 專案合成一張清單,形狀沿用舊 console
// 的 CodeReposView(元件共用)。資料用 github.ts、gitlab.ts 的 view 整理,不另外讀一次。
import type { Call } from "./adapter.ts";
import { credentialStates } from "./credentials.ts";
import { githubView } from "./github.ts";
import { gitlabView } from "./gitlab.ts";
import { ghBuildState, ghRunning, ghStateLabel, glBuildState, glStatusLabel } from "../lib/ciStatus.ts";

type View = Awaited<ReturnType<typeof githubView>> | Awaited<ReturnType<typeof gitlabView>>;

/** 一個平台的連線狀態(組織憑證 + 組織設定) */
const platformOf = (v: View, tracked: number, extra: Record<string, unknown> = {}) => ({
  configured: v.orgCredential.configured, loggedIn: v.loggedIn, account: v.orgCredential.account, error: v.snapshot.error ?? undefined,
  settingsError: v.settingsError, fetchedAt: v.snapshot.fetchedAt ?? undefined, busy: false, tracked, ...extra,
});

const baseRow = { description: "", defaultBranch: "", visibility: "", loaded: false, openPulls: 0, failingPulls: 0, failedRuns: 0, lastBuild: null as unknown };

function githubRows(gh: Awaited<ReturnType<typeof githubView>>) {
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

function gitlabRows(gl: Awaited<ReturnType<typeof gitlabView>>) {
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

/** 兩個平台的 view 合成 code_repos:GitHub 在前、GitLab 在後,各自照追蹤清單的順序 */
export function mergeCodeRepos(gh: Awaited<ReturnType<typeof githubView>>, gl: Awaited<ReturnType<typeof gitlabView>>) {
  return {
    github: platformOf(gh, gh.settings.repos.length),
    // GitLab 還要有伺服器網址才算設定好
    gitlab: platformOf(gl, gl.settings.projects.length, { configured: gl.configured, baseURL: gl.baseURL || undefined, insecure: false }),
    repos: [...githubRows(gh), ...gitlabRows(gl)],
  };
}

/** view code_repos 與 action code_repos_refresh(refresh = 兩個平台都重新讀) */
export async function codeReposView(call: Call, refresh = false) {
  const cred = await credentialStates(call);
  const [gh, gl] = await Promise.all([githubView(call, { refresh, cred: cred.github }), gitlabView(call, { refresh, cred: cred.gitlab })]);
  return mergeCodeRepos(gh, gl);
}

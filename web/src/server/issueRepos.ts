// Issue 表單的所屬倉庫候選:組織追蹤的 GitHub repo、GitLab 專案(核心的整合設定,成員可讀),加上其他 Issue 用過的。
// 這個組織沒有程式碼倉庫模組(路由不存在)或讀不到時,對應的清單是空的,不影響表單。
import { get } from "./client.ts";
import { attempt } from "./integrationShared.ts";
import { listIssues } from "./issues.ts";
import { listQuery } from "./query.ts";

export type IssueRepos = { github: string[]; gitlab: string[]; used: string[] };

/** Issue 用過的 repo(去重,不分大小寫,保留第一次的寫法) */
export function usedRepos(issues: { repo?: string }[]): string[] {
  const used = new Map<string, string>();
  for (const i of issues) if (i.repo && !used.has(i.repo.toLowerCase())) used.set(i.repo.toLowerCase(), i.repo);
  return [...used.values()];
}

export async function issueRepos(): Promise<IssueRepos> {
  const issues = await listIssues();
  const [gh, gl] = await Promise.all([attempt(() => get("/integrations/github")), attempt(() => get("/integrations/gitlab"))]);
  return { github: (gh.data?.repos ?? []) as string[], gitlab: (gl.data?.projects ?? []) as string[], used: usedRepos(issues) };
}
export const issueReposQuery = listQuery("issue_repos", issueRepos);

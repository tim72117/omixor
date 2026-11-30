// 程式碼倉庫與整合(GitHub、GitLab、憑證)的入口:view、action 的路由給各平台的轉換。給 adapter.ts 用。GCP 是 plugin(modules/gcp/)。
// 唯讀資料 + 組織設定;憑證:狀態,與組織管理員 write-only 的設定、刪除、重新驗證(credentials.ts)。server/webauth.go 的 webRoutes 開放的路由就是這裡用到的,別的不開。
import type { Call } from "./adapter.ts";
import type { Args } from "./args.ts";
import { codeReposView } from "./codeRepos.ts";
import { CONNECT_WRITES, connectState, connectTool, type ConnectKind } from "./connect.ts";
import { CREDENTIAL_WRITES, credentialTool } from "./credentials.ts";
import { GITHUB_WRITES, githubTool, githubView } from "./github.ts";
import { GITLAB_WRITES, gitlabTool, gitlabView } from "./gitlab.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES) */
export const INTEGRATION_WRITES = [...GITHUB_WRITES, ...GITLAB_WRITES, ...CREDENTIAL_WRITES, ...CONNECT_WRITES];

/** view 加上瀏覽器授權的狀態(組織管理員) */
export async function withConnect<T extends object>(call: Call, kind: ConnectKind, view: Promise<T>) {
  const [v, connect] = await Promise.all([view, connectState(call, kind)]);
  return { ...v, ...connect };
}

/** 不認得的名稱回 undefined */
export async function integrationsView(call: Call, name: string): Promise<unknown> {
  switch (name) {
    case "github": return withConnect(call, "github", githubView(call));
    case "gitlab": return withConnect(call, "gitlab", gitlabView(call));
    case "code_repos": return codeReposView(call);
  }
  return undefined;
}

/** 不認得的名稱回 undefined */
export async function integrationTool(call: Call, name: string, args: Args): Promise<unknown> {
  if (name === "code_repos_refresh") return codeReposView(call, true);
  for (const tool of [githubTool, gitlabTool, credentialTool, connectTool]) {
    const r = await tool(call, name, args);
    if (r !== undefined) return r;
  }
  return undefined;
}

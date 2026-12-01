// Jira → 核心 REST /api/orgs/{org}/integrations/jira(設定、專案、匯入)。
// 憑證是組織的 Jira API token / 個人存取權杖(核心 orgcreds 的 kind = jira;寫入走核心的 credentials 路由,畫面只看狀態)。
// 設定(網址、email)成員讀、組織管理員改;專案清單與匯入都是組織管理員(核心判斷,會動用組織共用的 Jira 憑證)。
import { changed, client, get, post } from "../../server/client.ts";
import { pick } from "../../server/args.ts";
import { credentialState, type OrgCredential } from "../../server/credentials.ts";
import { attempt } from "../../server/integrationShared.ts";
import { listQuery } from "../../server/query.ts";
import { credentialMethod, JIRA_CRED_KIND, type JiraView, type PageResult, type Project } from "./model.ts";

const BASE = "/integrations/jira";

/** 設定、憑證狀態、我能不能改 */
export async function jiraView(): Promise<JiraView> {
  const [settings, credential, canEdit] = await Promise.all([
    attempt(() => get(BASE + "/settings")),
    credentialState(JIRA_CRED_KIND).catch((): OrgCredential => ({ kind: JIRA_CRED_KIND, configured: false })),
    client().isAdmin(),
  ]);
  const st = settings.data ?? {};
  return {
    configured: !!st.baseUrl, baseURL: st.baseUrl ?? "", email: st.email ?? "", cloud: !!st.isCloud,
    auth: credential.method === "basic" ? "basic" : "bearer", loggedIn: credential.configured, account: credential.account ?? null,
    error: settings.error ?? credential.checkError ?? null, canEdit,
  };
}
export const jiraQuery = listQuery("jira", jiraView);

export type JiraSetup = { baseURL: string; email: string; token: string };

/**
 * 存網址與 email(設定),有給 token 就再存憑證(核心先向 Jira 驗證,不過不存)。
 * email 有給 = Jira Cloud 的 basic(送「email:token」),沒給 = Server / Data Center 的個人存取權杖(pat)。
 * 網址換了,核心會刪掉舊憑證,所以換網址要一起給 token。回傳不帶任何輸入
 */
async function setup(input: JiraSetup) {
  const email = input.email.trim();
  await post(BASE + "/settings", { baseUrl: input.baseURL, ...(email ? { email } : {}) });
  const token = input.token.trim();
  if (token) {
    const secret = email ? `${email}:${token}` : token;
    await post("/integrations/credentials/" + JIRA_CRED_KIND, { method: credentialMethod(secret), token: secret });
  }
}
export const setupJira = (input: JiraSetup) => changed(setup(input));

export const jiraProjects = async (): Promise<Project[]> => (await get(BASE + "/projects")) ?? [];

export type JiraImport = { projects: string[]; jql?: string; includeClosed?: boolean; max?: number; cursor?: string };
/** 一次一頁(見 model.ts) */
export const importJira = (input: JiraImport) => changed(post<PageResult>(BASE + "/import", pick(input, ["projects", "jql", "includeClosed", "max", "cursor"])));

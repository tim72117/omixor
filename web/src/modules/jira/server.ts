// Jira(view jira、action jira_setup / jira_projects / jira_import)→ 核心 REST /api/orgs/{org}/integrations/jira(設定、專案、匯入)。
// 給 modules/jira/index.ts(plugin)用,adapter.ts 經 modules/registry.ts 取得。
// 憑證是組織的 Jira API token / 個人存取權杖(核心 orgcreds 的 kind = jira;寫入走核心的 credentials 路由,畫面只看狀態)。
// 設定(網址、email)成員讀、組織管理員改;專案清單與匯入都是組織管理員(核心判斷,會動用組織共用的 Jira 憑證)。
import type { Call } from "../../server/adapter.ts";
import { pick, type Args } from "../../server/args.ts";
import { credentialState, type OrgCredential } from "../../server/credentials.ts";
import { attempt } from "../../server/integrationShared.ts";
import { credentialMethod } from "./model.ts";

/** 會改資料的名稱(plugin 的 writes;jira_projects 是讀取,不列) */
export const JIRA_WRITES = ["jira_setup", "jira_import"];

export const JIRA_CRED_KIND = "jira";

const BASE = "/integrations/jira";

/** view jira:設定、憑證狀態、我能不能改。畫面用的欄位同舊 console 的 jira view(configured、baseURL、auth、cloud、loggedIn、account、error) */
export async function jiraView(call: Call) {
  const [settings, credential, canEdit] = await Promise.all([
    attempt(() => call.get(BASE + "/settings")),
    credentialState(call, JIRA_CRED_KIND).catch((): OrgCredential => ({ kind: JIRA_CRED_KIND, configured: false })),
    call.isAdmin(),
  ]);
  const st = settings.data ?? {};
  return {
    configured: !!st.baseUrl, baseURL: st.baseUrl ?? "", email: st.email ?? "", cloud: !!st.isCloud,
    auth: credential.method === "basic" ? "basic" : "bearer", loggedIn: credential.configured, account: credential.account ?? null,
    error: settings.error ?? credential.checkError ?? null, canEdit, orgCredential: credential,
  };
}

/**
 * jira_setup:存網址與 email(設定),有給 token 就再存憑證(核心先向 Jira 驗證,不過不存)。
 * email 有給 = Jira Cloud 的 basic(送「email:token」),沒給 = Server / Data Center 的個人存取權杖(pat)。
 * 網址換了,核心會刪掉舊憑證,所以換網址要一起給 token。回傳不帶任何輸入
 */
async function setup(call: Call, args: Args) {
  const email = String(args.email ?? "").trim();
  await call.post(BASE + "/settings", { baseUrl: String(args.baseURL ?? ""), ...(email ? { email } : {}) });
  const token = String(args.token ?? "").trim();
  if (token) {
    const secret = email ? `${email}:${token}` : token;
    await call.post("/integrations/credentials/" + JIRA_CRED_KIND, { method: credentialMethod(secret), token: secret });
  }
  return { ok: true };
}

/** 不認得的名稱回 undefined */
export async function jiraTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "jira_setup": return setup(call, args);
    case "jira_projects": return (await call.get(BASE + "/projects")) ?? [];
    case "jira_import": return call.post(BASE + "/import", pick(args, ["projects", "jql", "includeClosed", "max", "cursor"]));
  }
  return undefined;
}

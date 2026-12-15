// 領域函式(src/server/*.ts 與 src/modules/*/api.ts)打的每個路由都要在伺服器的瀏覽器白名單(webRoutes.json,
// 由 server 的 TestWebRoutesFile 產生)裡:不在裡面的畫面一律拿到 403。
// 下面的表要列出每個匯出的函式與一組參數:漏掉新函式型別檢查不過(tsc -p contract),漏掉新檔案測試不過。
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import * as account from "../src/server/account.ts";
import * as activity from "../src/server/activity.ts";
import * as admin from "../src/server/admin.ts";
import * as agents from "../src/server/agents.ts";
import * as attachments from "../src/server/attachments.ts";
import * as badges from "../src/server/badges.ts";
import * as cabinet from "../src/server/cabinet.ts";
import * as chain from "../src/server/chain.ts";
import * as channels from "../src/server/channels.ts";
import * as codeRepos from "../src/server/codeRepos.ts";
import * as connect from "../src/server/connect.ts";
import * as credentials from "../src/server/credentials.ts";
import * as decisions from "../src/server/decisions.ts";
import * as diagram from "../src/server/diagram.ts";
import * as github from "../src/server/github.ts";
import * as gitlab from "../src/server/gitlab.ts";
import * as incidents from "../src/server/incidents.ts";
import * as issueRepos from "../src/server/issueRepos.ts";
import * as issues from "../src/server/issues.ts";
import * as members from "../src/server/members.ts";
import * as orgs from "../src/server/orgs.ts";
import * as projects from "../src/server/projects.ts";
import * as runners from "../src/server/runners.ts";
import * as system from "../src/server/system.ts";
import * as facebook from "../src/modules/facebook/api.ts";
import * as gcp from "../src/modules/gcp/api.ts";
import * as jira from "../src/modules/jira/api.ts";
import * as office from "../src/modules/office/api.ts";
import * as visitors from "../src/modules/visitors/api.ts";
import * as voice from "../src/modules/voice/api.ts";
import { setCapabilities } from "../src/server/scope.ts";
import { make } from "./serverHarness.ts";

type FunctionNames<M> = { [K in keyof M]: M[K] extends (...args: never[]) => unknown ? K : never }[keyof M];
/** 模組裡每個匯出函式的一組參數(查詢物件不用列,直接 load) */
type Calls<M> = { [K in FunctionNames<M>]: M[K] extends (...args: infer A) => unknown ? A : never };
type Domain<M> = { module: M; calls: Calls<M> };
const domain = <M>(module: M, calls: Calls<M>): Domain<M> => ({ module, calls });

const DOMAINS: Record<string, Domain<any>> = {
  account: domain(account, { account: [] }),
  admin: domain(admin, {
    listUsers: [], setUserDisabled: ["a@x", true], revokeUserOAuth: ["a@x"], auditLog: [100], auditQuery: [100], authStatus: [], testAuthConnection: [],
    ldapSettings: [], saveLdapSettings: [{ config: {} }], testLdapLogin: [{ config: {} }],
  }),
  badges: domain(badges, { badges: [] }),
  codeRepos: domain(codeRepos, { codeRepos: [true], refreshCodeRepos: [], mergeCodeRepos: [] as any }),
  connect: domain(connect, {
    connectState: ["github"], withConnect: ["github", Promise.resolve({})], startConnect: ["gcp"], finishConnect: ["gcp"],
    connectParam: ["gcp"], connectResultText: ["GitHub", "denied"], authorizeURL: ["github", "https://github.com/login/oauth/authorize?a=1"],
    appKind: ["gcp"], appCredentialJSON: ["gcp", "i", "s"],
  }),
  credentials: domain(credentials, {
    credentialStates: [], credentialState: ["github"], setCredential: ["github", { token: "t" }], deleteCredential: ["github"], testCredential: ["github"],
    credentialLabel: ["github"], credentialField: ["github"], credentialBody: ["github", {}], credentialErrorText: ["x"], credentialInputLabel: ["github"], credentialPlaceholder: ["gcp"],
  }),
  github: domain(github, {
    githubView: [], refreshGithub: [], githubJobs: ["o/r", 1], githubJobLog: ["o/r", 1], githubPull: ["o/r", 1], addGithubRepo: ["o/r"], removeGithubRepo: ["o/r"],
  }),
  gitlab: domain(gitlab, {
    gitlabView: [], refreshGitlab: [], gitlabJobs: ["g/p", 1], gitlabJobLog: ["g/p", 1, 10], gitlabMR: ["g/p", 1], saveGitlabURL: ["https://x"],
    addGitlabProject: ["g/p"], removeGitlabProject: ["g/p"],
  }),
  members: domain(members, { toMembers: [[]], orgMembers: [], saveMember: ["a@x", "member"], removeMember: ["a@x"], listPeople: [] }),
  orgs: domain(orgs, { orgIndex: [], slugOf: ["a"], createOrg: [{ name: "n" }], updateOrg: ["b", { name: "n" }] }),
  system: domain(system, { systemView: [], saveOrgFeatures: ["b", { reset: [] }], saveServerFeatures: [{ reset: [] }] }),
  "modules/facebook": domain(facebook, {
    facebookView: [], fbPages: [{}], fbPosts: [{ page: "1" }], fbInsights: [{ page: "1" }], fbScheduled: [{ page: "1" }], fbDrafts: [{}], fbDraftsQuery: [{}],
    saveDraft: [{ pageId: "1" }], deleteDraft: ["d"], publishDraft: ["d", { confirm: true }], resolveDraft: ["d", { confirm: true, outcome: "retry" }],
    cancelScheduled: ["1", { confirm: true }], saveFacebookSettings: [{ apiVersion: "", pages: [] }], startFacebookConnect: [], finishFacebookConnect: [],
  }),
  "modules/gcp": domain(gcp, {
    gcpData: [], refreshGcp: [], gcpRevisions: ["s"], gcpExecutions: ["j"], gcpLogs: [{ service: "s" }], gcpMetrics: ["s", 1],
    saveGcpSettings: [{ project: "p", region: "r", services: [], jobs: [] }],
  }),
  "modules/jira": domain(jira, { jiraView: [], setupJira: [{ baseURL: "https://j", email: "", token: "t" }], jiraProjects: [], importJira: [{ projects: [] }] }),
  "modules/office": domain(office, { viewerUrl: ["b"], officeLink: [] }),
  "modules/visitors": domain(visitors, { visitorsView: [], siteVisitors: ["1d"], saveVisitorsSettings: [{ baseUrl: "", name: "" }] }),
  "modules/voice": domain(voice, {
    voiceView: [], voiceJobs: [], voiceJob: ["j"], voiceJobQuery: [{ id: "j", rev: "r" }], saveVoiceSettings: [{ baseUrl: "", bucket: "", isProduction: true }],
    submitVoiceJob: [{ kind: "batch", script: "" }], cancelVoiceJob: ["j"], retryVoiceJob: ["j"], discardVoiceJob: ["j"], publishVoiceJob: ["j", true],
  }),
  activity: domain(activity, { activityPage: [{ before: 1, limit: 2 }], activityQuery: [{ limit: 2 }] }),
  agents: domain(agents, {
    agentsOverview: [], agentBadges: [], promptText: [{ id: "a", name: "n" }], agentPrompt: ["a"], saveAgent: [{ id: "a" }], deleteAgent: ["a", "b"],
    runRoutine: ["a", "r"], createTask: [{ agentId: "a", title: "t" }], cancelTask: ["T-1"], requeueTask: ["T-1"], replyTask: ["T-1", "x"], transferTasks: [{ from: "a", to: "b" }],
  }),
  attachments: domain(attachments, { uploadAttachment: ["AAAA"] }),
  cabinet: domain(cabinet, {
    cabinetContent: ["PRJ-1"], cabinetWithProjects: [""], projectCabinetQuery: ["PRJ-1"], getDoc: ["DOC-1"], docTemplate: ["DOC-1"],
    createDoc: [{ title: "t", body: "b", section: "s" }], updateDoc: ["DOC-1", { title: "t" }], deleteDoc: ["DOC-1"], saveCabinetLayout: [{ layout: [], expectedVersion: 0 }],
  }),
  chain: domain(chain, { getChain: [], chainOverview: [], saveChain: [[]] }),
  channels: domain(channels, {
    listChannels: [], channelBadges: [], channelOverview: [], createChannel: [{ name: "n" }], updateChannel: ["C-1", { name: "n" }],
    changeChannelMembers: ["C-1", { add: [] }], channelMessages: ["C-1", { limit: 1 }], postMessage: ["C-1", "x"], markChannelRead: ["C-1", "M-1"],
  }),
  decisions: domain(decisions, {
    listDecisions: [{ issue: "ISS-1" }], decisionsQuery: [{}], addDecision: [{ kind: "help", title: "t" }], answerDecision: ["DEC-1", { answer: "done" }],
    withdrawDecision: ["DEC-1"], reopenDecision: ["DEC-1"], decisionToIssue: ["DEC-1"],
  }),
  diagram: domain(diagram, { renderDiagram: ["flowchart", "x"] }),
  incidents: domain(incidents, {
    listIncidents: [], incidentBadges: [], declareIncident: [{ title: "t", sev: 1, impact: "i", commander: "c", services: [] }],
    updateIncident: ["INC-1", { note: "n" }], addIncidentNote: ["INC-1", "n"],
  }),
  issueRepos: domain(issueRepos, { usedRepos: [[]], issueRepos: [] }),
  issues: domain(issues, {
    listIssues: [""], developmentBadges: [], searchIssues: [{}], issueSearchQuery: [{}], issueBoard: [{}], issueBoardQuery: [{}], listTrash: [], resolveIssueRef: ["ISS-1"],
    createIssue: [{ title: "t" }], editIssue: ["ISS-1", { title: "t", comment: "c" }], acceptIssue: ["ISS-1"], releaseIssue: ["ISS-1"],
    deleteIssue: ["ISS-1"], restoreIssue: ["ISS-1"], purgeIssue: ["ISS-1"], listItems: ["ISS-1", true], itemsQuery: ["ISS-1"],
    claimItem: ["ISS-1.1"], reportItem: ["ISS-1.1", { status: "todo" }], cancelItem: ["ISS-1.1"],
  }),
  projects: domain(projects, {
    listProjects: [], createProject: [{ name: "p" }], updateProject: ["PRJ-1", { name: "p" }], deleteProject: ["PRJ-1"], listProjectMembers: ["PRJ-1"],
    projectMembersQuery: ["PRJ-1"], setProjectMember: ["PRJ-1", "user:a", "member"], removeProjectMember: ["PRJ-1", "user:a"],
    linkProjectRepo: ["PRJ-1", "o/r"], unlinkProjectRepo: ["PRJ-1", "o/r"],
  }),
  runners: domain(runners, {
    runnersOverview: [], runnerRun: ["r", "x"], runnerRunQuery: [{ runner: "r", run: "x" }], taskPreview: ["T-1"], runnerSettings: ["r"],
    runnerSettingsQuery: ["r"], sendRunnerCommand: ["r", { action: "stop" }],
    saveRunnerSetting: ["r", { agentId: "a", autoRun: false, model: "", effort: "", timeoutMinutes: 1, baseRevision: "" }],
  }),
};
/** 不打伺服器的函式 */
const PURE = new Set([
  "agents.promptText", "issueRepos.usedRepos", "codeRepos.mergeCodeRepos", "members.toMembers", "orgs.slugOf", "modules/office.viewerUrl",
  ...["connectParam", "connectResultText", "authorizeURL", "appKind", "appCredentialJSON"].map((n) => "connect." + n),
  ...["credentialLabel", "credentialField", "credentialBody", "credentialErrorText", "credentialInputLabel", "credentialPlaceholder"].map((n) => "credentials." + n),
]);
/**
 * 不需要在白名單的路由:/api/version 不是要登入權限的核心路由;office 只編進本機發行組合,
 * 它的路由由模組自己的測試檢查(core/modules/office)
 */
const exempt = (r: string) => r === "GET /api/version" || r.startsWith("GET /api/orgs/b/office/");

const isQuery = (v: any): v is { load: () => Promise<unknown> } => typeof v?.load === "function";

const patterns: string[] = JSON.parse(readFileSync(new URL("./webRoutes.json", import.meta.url), "utf8"));
const allowed = patterns.map((p) => new RegExp("^" + p.replace(/\{[^}]+\}/g, "[^/]+") + "$"));

test("領域函式打的路由都在伺服器的瀏覽器白名單裡", async () => {
  setCapabilities({ sections: ["system"], devTabs: [] });
  const denied: string[] = [];
  const silent: string[] = [];
  for (const [file, { module, calls }] of Object.entries(DOMAINS)) {
    for (const [name, value] of Object.entries(module as Record<string, any>)) {
      if (typeof value !== "function" && !isQuery(value)) continue;
      // 讓條件式的讀取(有憑證、有追蹤的 repo、有「系統」頁…)也送出
      const a = make("b", {
        "/api/orgs/b/cabinet": { layout: [] }, "/api/orgs/b/cabinet?project=PRJ-1": { layout: [] },
        "/api/orgs/b/integrations/credentials": ["github", "gitlab", "gcp"].map((kind) => ({ kind, configured: true })),
        "/api/orgs/b/integrations/github": { repos: ["o/r"] }, "/api/orgs/b/integrations/gitlab": { baseUrl: "https://x", projects: ["g/p"] },
        "/api/orgs/b/integrations/gcp/settings": { project: "p", region: "r" }, "/api/orgs/b/integrations/connect/github": { available: true },
      });
      // 假的回應內容可能讓轉換本身失敗,這裡只管送出了什麼
      try {
        const out = isQuery(value) ? value.load() : value(...(calls as Record<string, any[]>)[name]);
        await (isQuery(out) ? out.load() : out);
      } catch { /* 見上 */ }
      const sent = a.calls.map((c) => c.split(" ").slice(0, 2)).map(([method, url]) => `${method} ${url.split("?")[0]}`);
      if (!sent.length && !PURE.has(`${file}.${name}`)) silent.push(`${file}.${name}`);
      for (const r of sent) if (!exempt(r) && !allowed.some((re) => re.test(r))) denied.push(`${file}.${name}: ${r}`);
    }
  }
  setCapabilities(undefined);
  assert.deepEqual(silent, []);
  assert.deepEqual(denied, []);
});

const src = new URL("../src/", import.meta.url);
const files = readdirSync(src, { recursive: true }).filter((f) => /\.tsx?$/.test(f) && !/^samples\//.test(f));
/** 有沒有從 server/client 拿「值」(import type 不算) */
const usesClient = (f: string) => /^(import|export) (?!type )[^;]*?from "[./]*(server\/)?client(\.ts)?";/m.test(readFileSync(new URL(f, src), "utf8"));

test("用 get / post / put 的檔案都列在上面的表(畫面不自己拼路徑)", () => {
  const found = files.filter(usesClient).filter((f) => f !== "api.ts").sort();
  // badges 只組合別的領域函式,自己不打路由(codeRepos 也只是組合,但重新整理用 client 的 refreshed)
  const listed = Object.keys(DOMAINS).filter((d) => d !== "badges").map((d) => (d.startsWith("modules/") ? `${d}/api.ts` : `server/${d}.ts`));
  // lib/directory.tsx 只用 selfHandle(不打伺服器)
  assert.deepEqual(found.filter((f) => f !== "lib/directory.tsx"), listed.sort());
});

// 查詢快取用 key 分:兩個查詢同一個 key 會互相拿到對方的資料
test("沒有參數的查詢 key 不重複", () => {
  const keys = Object.values(DOMAINS).flatMap(({ module }) => Object.values(module as Record<string, any>).filter(isQuery).map((q: any) => q.key as string));
  assert.ok(keys.length > 15, "掃到的查詢太少:" + keys.length);
  assert.deepEqual(keys.filter((k, i) => keys.indexOf(k) !== i), []);
});

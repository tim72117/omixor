// omixor server 的資料層:把畫面用的 view / action / tool 名稱(console 後端的 API)轉成核心 REST API(core/api)。
// 只有 api.ts 用。不依賴 React 與瀏覽器(http、組織選擇由呼叫端給;測試在 contract/serverAdapter.test.ts)。
// 權限、組織隔離、受限專案一律由伺服器判斷,這裡不過濾。畫面沒有後端的名稱:清單回空的,其他丟 404。
// 要用新的核心路由時,server/webauth.go 的 webRoutes 也要開放(瀏覽器登入預設拒絕)。
import { ApiError } from "../lib/http.ts";
import { activityTool } from "./activity.ts";
import { ADMIN_WRITES, adminAuthView, adminLdapView, adminTool, adminUsersView } from "./admin.ts";
import { AGENT_WRITES, agentBadges, agentsView, agentTool } from "./agents.ts";
import { CABINET_WRITES, cabinetTool, cabinetView } from "./cabinet.ts";
import { CHAIN_WRITES, chainTool, chainView } from "./chain.ts";
import { CHANNEL_WRITES, channelBadges, channelTool, channelsView } from "./channels.ts";
import { decisionTool } from "./decisionTools.ts";
import { diagramTool } from "./diagram.ts";
import { issueReposView } from "./issueRepos.ts";
import { INTEGRATION_WRITES, integrationTool, integrationsView } from "./integrations.ts";
import { INCIDENT_WRITES, incidentBadges, incidentTool, incidentsView } from "./incidents.ts";
import { PROJECT_WRITES, projectList, projectTool } from "./projects.ts";
import { RUNNER_WRITES, runnerTool, runnersView } from "./runners.ts";
import { MEMBER_WRITES, memberTool, membersView } from "./members.ts";
import { ORG_WRITES, orgTool } from "./orgs.ts";
import { SYSTEM_WRITES, systemTool, systemView } from "./system.ts";
import { pick, query, seg, type Args } from "./args.ts";
import { pluginActions, pluginViews, pluginWrites } from "../modules/registry.ts";

export type ServerHttp = {
  /** GET,回傳整個 JSON 回應 */
  get: (url: string) => Promise<any>;
  /** POST,回傳回應的 result */
  post: (url: string, body: unknown) => Promise<any>;
  /** PUT,回傳回應的 result */
  put: (url: string, body: unknown) => Promise<any>;
};

export type ServerDeps = {
  http: ServerHttp;
  /** 這個分頁選的組織(lib/orgSelection.ts) */
  org: { selected: () => string; select: (id: string) => void; reload: () => void };
  user: () => { id: string; name: string; email?: string } | undefined;
  origin: string;
};

type Org = { id: string; name: string; symbol?: string; color?: string; note?: string; myRole?: string };

/** 沒有後端的清單型 view(共用元件照常運作) */
const EMPTY_LISTS = new Set(["automations", "automation_runs", "approvals", "services", "servers", "repos", "pull_requests", "work_items", "alerts", "on_call"]);

/** 會改資料的 action / tool(api.ts 做完後重讀畫面;讀取的不能列在這裡,否則會一直重讀) */
const WRITES = new Set([
  "issue_create", "issue_update", "issue_accept", "issue_delete", "issue_restore", "issue_purge",
  "issue_item_claim", "issue_item_report", "issue_item_update",
  "issue_decision_add", "issue_decision_answer", "issue_decision_to_issue", "issue_decision_withdraw", "issue_decision_reopen",
  ...AGENT_WRITES, ...RUNNER_WRITES, ...CABINET_WRITES, ...CHANNEL_WRITES, ...INCIDENT_WRITES, ...PROJECT_WRITES, ...CHAIN_WRITES, ...INTEGRATION_WRITES, ...MEMBER_WRITES, ...SYSTEM_WRITES, ...ORG_WRITES, ...ADMIN_WRITES,
]);
/** 內建的加上 plugin 登記的(plugin 在啟動後才登記,所以每次現算) */
const isWrite = (name: string) => WRITES.has(name) || pluginWrites().includes(name);

const unavailable = (name: string) => new ApiError(`這台伺服器沒有提供這個功能(${name})`, 404);

const issue = (i: any) => ({ ...i, labels: i?.labels ?? [], comments: i?.comments ?? [] });
const issues = (l: any) => (Array.isArray(l) ? l.map(issue) : []);

/** 頭像底色:由帳號算出固定的顏色 */
const colorOf = (s: string) => [0x3b82f6, 0x10b981, 0xf59e0b, 0x8b5cf6, 0xef4444, 0x14b8a6][[...s].reduce((n, c) => n + c.charCodeAt(0), 0) % 6];

export type Call = {
  /** 不限組織的核心路由(/api/orgs:建立、改外觀) */
  http: ServerHttp;
  /** /api/orgs/<目前組織><path> */
  org: (path: string) => Promise<string>;
  get: (path: string) => Promise<any>;
  post: (path: string, body?: unknown) => Promise<any>;
  put: (path: string, body?: unknown) => Promise<any>;
  /** 目前組織的 id、我在這個組織是不是管理員(只用來決定畫面能不能編輯;真正的權限由核心判斷) */
  orgId: () => Promise<string>;
  isAdmin: () => Promise<boolean>;
};

export function createServerAdapter({ http, org, user, origin }: ServerDeps) {
  let known: Promise<Org[]> | undefined;

  const orgList = () => {
    if (known) return known;
    const asked: Promise<Org[]> = http.get("/api/orgs").then((b) => b?.result ?? []);
    known = asked;
    asked.catch(() => { if (known === asked) known = undefined; });
    return asked;
  };

  const current = async (): Promise<Org> => {
    const list = await orgList();
    const o = list.find((x) => x.id === org.selected()) ?? list[0];
    if (!o) throw new ApiError("還沒有加入任何組織", 403);
    if (!org.selected()) org.select(o.id);
    return o;
  };

  const call: Call = {
    http,
    org: async (path) => `/api/orgs/${seg((await current()).id)}${path}`,
    get: async (path) => (await http.get(await call.org(path)))?.result,
    post: async (path, body = {}) => http.post(await call.org(path), body),
    put: async (path, body = {}) => http.put(await call.org(path), body),
    orgId: async () => (await current()).id,
    isAdmin: async () => (await current()).myRole === "admin",
  };

  const allIssues = async (q = "") => issues(await call.get("/issues" + q));

  async function developmentBadges(): Promise<Record<string, number>> {
    const n = (await allIssues()).filter((i) => i.status === "open" && (i.priority === "urgent" || i.priority === "high")).length;
    return n ? { development: n } : {};
  }

  /** 側邊欄徽章:各頁面各自算;某一頁(例如組織關掉那個功能)讀不到不影響其他頁 */
  async function badges(): Promise<Record<string, number>> {
    const parts = await Promise.all([developmentBadges, channelBadges.bind(null, call), incidentBadges.bind(null, call), agentBadges.bind(null, call)].map((f) => f().catch(() => ({}))));
    return Object.assign({}, ...parts);
  }

  async function view(name: string): Promise<unknown> {
    const u = user();
    const self = u?.email || u?.id || "";
    // plugin 的 view 優先(沒掛上的 plugin 沒有登記,照原本的規則)
    const plugged = pluginViews()[name];
    if (plugged) return plugged(call);
    if (EMPTY_LISTS.has(name)) return [];
    switch (name) {
      case "orgs": {
        const list = await orgList();
        const selected = org.selected();
        // 選的組織不能用了(被移出、刪除):換一個並重新載入,不留它的快取
        if (selected && !list.some((o) => o.id === selected)) {
          org.select(list[0]?.id ?? "");
          org.reload();
        }
        const cur = list.find((o) => o.id === selected)?.id ?? list[0]?.id ?? "";
        return { current: cur, orgs: list.map((o) => ({ ...o, symbol: o.symbol || "building.2", color: o.color || "blue" })) };
      }
      case "account": {
        const v = await http.get("/api/version");
        return { localStorage: "postgres", self, features: [...(v?.features ?? []), "issue_decision_withdraw", "issue_decision_reopen"] };
      }
      case "me": return { id: self, name: u?.name || self, signedIn: true };
      case "mcp": return { status: { state: "listening" }, url: origin + "/mcp" };
      case "nav": return { section: "development", env: "production", timeRange: "24h" };
      case "members": return membersView(call);
      case "system": return systemView(call);
      case "admin_users": return adminUsersView(call);
      case "admin_auth": return adminAuthView(call);
      case "admin_ldap": return adminLdapView(call);
      case "people": {
        const l: any[] = (await call.get("/actors?kind=user&status=all")) ?? [];
        return l.map((a) => ({ id: a.handle, name: a.name || a.handle, role: "", colorHex: colorOf(a.handle) }));
      }
      case "agents": return agentsView(call);
      case "cabinet": return cabinetView(call);
      case "runners": return runnersView(call);
      case "projects": return projectList(call);
      case "issues": return allIssues();
      case "issue_repos": return issueReposView(call, await allIssues());
      case "badges": return badges();
    }
    for (const v of [() => channelsView(call, name, self), () => incidentsView(call, name), () => chainView(call, name), () => integrationsView(call, name)]) {
      const r = await v();
      if (r !== undefined) return r;
    }
    throw unavailable(name);
  }

  const one = (id: unknown, rest = "") => `/issues/${seg(id)}${rest}`;
  /** 子項 key 是「<Issue key>.<序號>」 */
  const item = (id: unknown, rest: string) => one(String(id).slice(0, String(id).lastIndexOf(".")), `/items/${seg(id)}/${rest}`);

  async function run(name: string, args: Args): Promise<unknown> {
    switch (name) {
      // 只在瀏覽器的狀態
      case "navigate": return {};
      case "issue_query": {
        // counts、total 只看專案範圍,其他條件不影響(同 console 的 issue_query)
        const all = await allIssues(query(args, ["project"]));
        const list = await allIssues(query(args, ["q", "status", "priority", "label", "repo", "assignee", "project", "sort"]));
        const count = (s: string) => all.filter((i) => i.status === s).length;
        return { issues: list, total: all.length, counts: { all: all.length, open: count("open"), closed: count("closed") } };
      }
      case "issue_board": {
        const b = await call.get("/issues/board" + query(args, ["q", "priority", "label", "repo", "assignee", "project"]));
        return { ...b, labels: b?.labels ?? [], columns: (b?.columns ?? []).map((c: any) => ({ ...c, issues: issues(c.issues) })) };
      }
      case "issue_trash": return allIssues("?deleted=1");
      case "issue_resolve": {
        const i = await call.get(one(args.ref));
        return { id: i.id, key: i.key, deleted: !!i.deletedAt };
      }
      case "issue_delete": return call.post(one(args.id, "/delete"));
      case "issue_restore": return issue(await call.post(one(args.id, "/restore")));
      case "issue_purge": return call.post(one(args.id, "/purge"));
      case "issue_create":
        return issue(await call.post("/issues", pick(args, ["title", "body", "priority", "labels", "repo", "project"])));
      case "issue_update": {
        const patch = pick(args, ["title", "body", "status", "priority", "labels", "repo", "project", "assignee", "version"]);
        let out: any;
        if (Object.keys(patch).some((k) => k !== "version")) out = await call.post(one(args.id), patch);
        if (typeof args.comment === "string") out = await call.post(one(args.id, "/comments"), { text: args.comment });
        return out && issue(out);
      }
      case "issue_accept": return issue(await call.post(one(args.id, args.release ? "/release" : "/accept")));
      case "issue_items": {
        const items: any[] = (await call.get(one(args.issue, "/items" + (args.include_done ? "?includeDone=1" : "")))) ?? [];
        return { issue: args.issue, total: items.length, open: items.filter((i) => i.status !== "done" && i.status !== "canceled").length, items };
      }
      case "issue_item_claim": return call.post(item(args.id, "claim"));
      case "issue_item_report":
        return call.post(item(args.id, "report"), {
          ...pick(args, ["status", "evidence", "note"]),
          ...(args.block_reason ? { blockReason: args.block_reason } : {}),
          ...(args.wait_for_kind ? { waitForKind: args.wait_for_kind } : {}),
          ...(args.wait_for ? { waitFor: args.wait_for } : {}),
        });
      case "issue_item_update":
        if (args.cancel === true) return call.post(item(args.id, "cancel"));
        break;
    }
    const plugged = pluginActions()[name];
    if (plugged) return plugged(args, call);
    for (const tool of [decisionTool, agentTool, runnerTool, memberTool, orgTool, systemTool, adminTool, cabinetTool, projectTool, channelTool, incidentTool, chainTool, integrationTool, diagramTool, activityTool]) {
      const r = await tool(call, name, args);
      if (r !== undefined) return r;
    }
    throw unavailable(name);
  }

  return {
    /** 下次重新讀組織清單(定期重讀、寫入之後) */
    invalidate() {
      known = undefined;
    },
    /** GET /api/view/<名稱> */
    async get(url: string): Promise<unknown> {
      if (url.startsWith("/api/view/")) return view(url.slice("/api/view/".length));
      throw unavailable(url);
    },
    /** POST /api/action/<名稱>、/api/tool/<名稱>、/api/attachments;write = 做完要重讀畫面 */
    async post(url: string, args: unknown): Promise<{ data: unknown; write: boolean }> {
      const a = (args ?? {}) as Args;
      if (url === "/api/attachments") {
        const r = await call.post("/attachments", { data: a.data });
        return { data: { url: "/api/attachments/" + r.id }, write: false };
      }
      const m = /^\/api\/(?:action|tool)\/([a-z0-9_]+)$/.exec(url);
      if (!m) throw unavailable(url);
      return { data: await run(m[1], a), write: isWrite(m[1]) };
    },
  };
}

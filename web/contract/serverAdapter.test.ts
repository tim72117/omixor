// omixor server 的資料層(src/server):view / action / tool → 核心 REST,以及能力判斷
import { test } from "node:test";
import assert from "node:assert/strict";
import { make, statusOf, ORGS } from "./serverHarness.ts";
import { attachmentSrc, backendDevTabs, backendHas, setCapabilities } from "../src/server/scope.ts";
import { loginErrorText } from "../src/auth/serverLoginError.ts";
import { ApiError } from "../src/lib/http.ts";
import { ghBuildState, ghStateLabel, glBuildState, glStatusLabel } from "../src/lib/ciStatus.ts";

test("orgs:沒選過用第一個;選的不能用了就換掉並重新載入", async () => {
  const a = make();
  assert.equal(((await a.adapter.get("/api/view/orgs")) as any).current, "a");
  assert.equal(a.reloads(), 0);
  const gone = make("z");
  await gone.adapter.get("/api/view/orgs");
  assert.equal(gone.org(), "a");
  assert.equal(gone.reloads(), 1);
});

test("view:打目前組織的核心 REST;沒有後端的清單是空的、其他 404", async () => {
  const a = make("b");
  await a.adapter.get("/api/view/issues");
  assert.ok(a.calls.includes("GET /api/orgs/b/issues"));
  assert.deepEqual(await a.adapter.get("/api/view/pull_requests"), []);
  assert.equal(((await a.adapter.get("/api/view/members")) as any).canEdit, true);
  assert.equal(((await a.adapter.get("/api/view/me")) as any).id, "amy@x");
  assert.ok(((await a.adapter.get("/api/view/account")) as any).features.includes("issue_accept"));
  assert.equal(await statusOf(a.adapter.get("/api/view/connections")), 404);
  assert.equal(await statusOf(a.adapter.post("/api/action/server_reboot", {})), 404);
});

test("issue_query:counts 只看專案範圍,清單照條件", async () => {
  const a = make("a", {
    "/api/orgs/a/issues?project=PRJ-1": [{ id: "1", status: "open" }, { id: "2", status: "closed" }],
    "/api/orgs/a/issues?status=open&project=PRJ-1": [{ id: "1", status: "open" }],
  });
  const r = (await a.adapter.post("/api/action/issue_query", { q: "", status: "open", project: "PRJ-1" })).data as any;
  assert.deepEqual(r.counts, { all: 2, open: 1, closed: 1 });
  assert.equal(r.total, 2);
  assert.deepEqual(r.issues[0].comments, []);
});

test("寫入:路由、參數改名、只有寫入要求重讀", async () => {
  const a = make("a");
  const up = await a.adapter.post("/api/tool/issue_update", { id: "ISS-1", return: "full", version: 3, status: "closed" });
  assert.equal(up.write, true);
  await a.adapter.post("/api/tool/issue_update", { id: "ISS-1", return: "full", comment: "hi" });
  await a.adapter.post("/api/tool/issue_accept", { id: "ISS-1", release: true });
  await a.adapter.post("/api/tool/issue_item_report", { id: "ISS-1.2", status: "blocked", block_reason: "r", wait_for_kind: "external", wait_for: "w" });
  await a.adapter.post("/api/tool/issue_item_update", { id: "ISS-1.2", cancel: true });
  await a.adapter.post("/api/tool/issue_decision_add", { kind: "help", title: "t", source_issue: "ISS-1" });
  await a.adapter.post("/api/tool/issue_decision_answer", { id: "DEC-1", answer: "done" });
  const img = await a.adapter.post("/api/attachments", { data: "AAAA" });
  assert.deepEqual(img.data, { url: "/api/attachments/x" });
  assert.deepEqual(a.calls.filter((c) => c.startsWith("POST")), [
    'POST /api/orgs/a/issues/ISS-1 {"status":"closed","version":3}',
    'POST /api/orgs/a/issues/ISS-1/comments {"text":"hi"}',
    "POST /api/orgs/a/issues/ISS-1/release {}",
    'POST /api/orgs/a/issues/ISS-1/items/ISS-1.2/report {"status":"blocked","blockReason":"r","waitForKind":"external","waitFor":"w"}',
    "POST /api/orgs/a/issues/ISS-1/items/ISS-1.2/cancel {}",
    'POST /api/orgs/a/decisions {"kind":"help","title":"t","sourceIssue":"ISS-1"}',
    'POST /api/orgs/a/decisions/DEC-1/answer {"answer":"done"}',
    'POST /api/orgs/a/attachments {"data":"AAAA"}',
  ]);
  for (const read of ["/api/action/issue_board", "/api/tool/issue_items", "/api/tool/issue_decisions"])
    assert.equal((await a.adapter.post(read, { issue: "ISS-1" })).write, false, read);
});

test("能力:還沒讀到 capabilities 不擋;server 只有列出的", () => {
  const id = "0123456789abcdef0123456789abcdef.png";
  setCapabilities(undefined);
  assert.ok(backendHas("settings") && backendHas("development.repos"));
  assert.deepEqual(backendDevTabs(["overview", "board", "repos"]), ["overview", "board", "repos"]);
  assert.equal(attachmentSrc("/api/attachments/" + id, "a"), "/api/attachments/" + id);
  setCapabilities({ sections: ["development", "cabinet", "incidents"], devTabs: ["board", "issues", "decisions"], tabs: { incidents: ["list", "stats"] } });
  assert.ok(backendHas("development") && backendHas("development.board"));
  assert.ok(!backendHas("settings") && !backendHas("overview") && !backendHas("assistant") && !backendHas("development.repos"));
  // 其他頁面:沒列的頁面沒有;有列但沒給分頁清單 = 分頁全有;有給的只有列出的
  assert.ok(backendHas("cabinet") && backendHas("cabinet.docs") && backendHas("incidents.list") && backendHas("incidents.stats"));
  assert.ok(!backendHas("channels") && !backendHas("incidents.oncall") && !backendHas("pipelines"));
  // AI 自動化:只有組織鏈(待核准、角色、派發、需要處理、執行日誌、流程、紀錄、成效都沒有)
  setCapabilities({ sections: ["automation"], devTabs: [], tabs: { automation: ["chain"] } });
  assert.ok(backendHas("automation") && backendHas("automation.chain"));
  for (const t of ["inbox", "agents", "dispatch", "runner", "facebook", "flows", "runs", "insights"]) assert.ok(!backendHas("automation." + t), t);
  setCapabilities({ sections: ["development", "cabinet", "incidents"], devTabs: ["board", "issues", "decisions"], tabs: { incidents: ["list", "stats"] } });
  assert.deepEqual(backendDevTabs(["overview", "board", "issues", "repos"]), ["board", "issues"]);
  assert.equal(attachmentSrc("/api/attachments/" + id, "a"), "/api/web/orgs/a/attachments/" + id);
  assert.equal(attachmentSrc("https://example.test/x.png", "a"), "https://example.test/x.png");
  setCapabilities(undefined);
});

test("登入錯誤只顯示固定的說明", () => {
  assert.equal(loginErrorText(null), undefined);
  assert.ok(loginErrorText("denied")!.includes("權限"));
  assert.equal(loginErrorText("<script>"), loginErrorText("unavailable"));
});

const TEMPLATE = { template: { docId: "DOC-2", html: "<h1></h1>", css: "" } };

test("文件櫃:cabinet_query 帶專案清單;找不到的文件是 null;存檔、搬移、刪除", async () => {
  const a = make("a", {
    "/api/orgs/a/cabinet?project=PRJ-1": { project: "PRJ-1", layout: [{ id: "docs" }], docs: [{ id: "DOC-1", tags: null }], layoutVersion: 2 },
    "/api/orgs/a/cabinet": { layout: [], docs: [] },
    "/api/orgs/a/projects": [{ id: "PRJ-1", name: "p" }],
    "/api/orgs/a/docs/DOC-9": new ApiError("找不到文件", 404),
    "/api/orgs/a/docs/DOC-1/template": TEMPLATE,
    "/api/orgs/a/docs/DOC-1/delete": new ApiError("找不到文件", 404),
  });
  const q = (await a.adapter.post("/api/action/cabinet_query", { project: "PRJ-1" })).data as any;
  assert.equal(q.project, "PRJ-1");
  assert.deepEqual(q.docs, [{ id: "DOC-1", tags: [] }]);
  assert.deepEqual(q.projects, [{ id: "PRJ-1", name: "p", repos: [] }]);
  assert.equal(q.layoutVersion, 2);
  assert.equal(q.layoutSaved, false);
  // 未分專案:不帶 project 參數;專案清單讀不到只影響 projectsError
  const none = make("a", { "/api/orgs/a/cabinet": { layout: null, docs: null }, "/api/orgs/a/projects": new ApiError("沒有權限", 403) });
  const n = (await none.adapter.post("/api/action/cabinet_query", {})).data as any;
  assert.ok(none.calls.includes("GET /api/orgs/a/cabinet"));
  assert.deepEqual([n.project, n.layout, n.docs, n.projects, n.projectsError], ["", [], [], [], "沒有權限"]);

  assert.equal((await a.adapter.post("/api/action/cabinet_doc_get", { id: "DOC-9" })).data, null);
  assert.deepEqual((await a.adapter.post("/api/action/cabinet_doc_template", { id: "DOC-1" })).data, TEMPLATE);
  assert.equal((await a.adapter.post("/api/action/cabinet_doc_delete", { id: "DOC-1" })).write, true);
  const w = make("a", { "/api/orgs/a/cabinet": { layout: [], docs: [] } });
  await w.adapter.post("/api/tool/doc_save", { project: "PRJ-1", section: "docs", tab: "/docs/x", title: "t", body: "b", agent: "bot" });
  await w.adapter.post("/api/tool/doc_save", { id: "DOC-1", title: "t2", body: "b2" });
  await w.adapter.post("/api/tool/doc_save", { id: "DOC-1", project: "", section: "docs" });
  assert.deepEqual(w.calls.filter((c) => c.startsWith("POST")), [
    'POST /api/orgs/a/docs {"project":"PRJ-1","title":"t","body":"b","section":"docs","tab":"/docs/x"}',
    'POST /api/orgs/a/docs/DOC-1 {"title":"t2","body":"b2"}',
    'POST /api/orgs/a/docs/DOC-1 {"section":"docs","project":""}',
  ]);
  assert.equal((await a.adapter.post("/api/action/cabinet_query", {})).write, false);
});

test("文件櫃結構與專案管理:路由、參數、寫入要重讀(專案成員與倉庫連結見 serverAdmin.test.ts)", async () => {
  const w = make("a", { "/api/orgs/a/cabinet/layout": [{ id: "docs" }], "/api/orgs/a/projects/PRJ-1": { id: "PRJ-1", repos: null } });
  const layout = [{ id: "docs", label: "文件", path: "", tabs: [] }];
  const saved = await w.adapter.post("/api/action/cabinet_layout_save", { layout, expectedVersion: 3, project: "PRJ-1", junk: 1 });
  assert.equal(saved.write, true);
  await w.adapter.post("/api/action/cabinet_layout_save", { layout, expectedVersion: 0 });
  const made = await w.adapter.post("/api/action/project_create", { name: "p", description: "d", key: "AB", restricted: true, id: "no" });
  assert.equal(made.write, true);
  const upd = await w.adapter.post("/api/action/project_update", { id: "PRJ-1", name: "p2", key: "" });
  assert.deepEqual((upd.data as any).repos, []);
  assert.equal((await w.adapter.post("/api/action/project_delete", { id: "PRJ-1" })).write, true);
  assert.deepEqual(w.calls.filter((c) => !c.startsWith("GET")), [
    `POST /api/orgs/a/cabinet/layout ${JSON.stringify({ project: "PRJ-1", layout, expectedVersion: 3 })}`,
    `POST /api/orgs/a/cabinet/layout ${JSON.stringify({ layout, expectedVersion: 0 })}`,
    'POST /api/orgs/a/projects {"name":"p","description":"d","key":"AB","restricted":true}',
    'PUT /api/orgs/a/projects/PRJ-1 {"name":"p2","key":""}',
    "POST /api/orgs/a/projects/PRJ-1/delete {}",
  ]);
  // 版本衝突:核心的 409 與目前版本照樣丟給畫面
  const clash = make("a", { "/api/orgs/a/cabinet/layout": new ApiError("結構已被別人更新", 409, { currentVersion: 5 }) });
  const err: any = await clash.adapter.post("/api/action/cabinet_layout_save", { layout: [] }).then(() => undefined, (e) => e);
  assert.deepEqual([err?.status, err?.data?.currentVersion], [409, 5]);
  assert.equal(await statusOf(w.adapter.post("/api/action/cabinet_import", {})), 404);
});

test("組織鏈:view 帶成員與是否能改;存檔只送 from、to、label", async () => {
  const reply = { "/api/orgs/b/chain": { edges: null, updatedAt: "t" }, "/api/orgs/b/actors?kind=user": [{ handle: "amy@x", name: "Amy" }] };
  const a = make("b", reply);
  const v = (await a.adapter.get("/api/view/org_chain")) as any;
  assert.deepEqual(v, { org: "b", canEdit: true, chain: { edges: [], updatedAt: "t" }, members: [{ email: "amy@x", name: "Amy", role: "" }] });
  assert.equal(((await make("a", { "/api/orgs/a/chain": { edges: [] } }).adapter.get("/api/view/org_chain")) as any).canEdit, false);
  const saved = await a.adapter.post("/api/action/chain_save", { edges: [{ from: "user:amy@x", to: "agent:bot", label: "任務", fromActor: { id: 1 } }] });
  assert.equal(saved.write, true);
  assert.deepEqual(a.calls.filter((c) => c.startsWith("POST")), ['POST /api/orgs/b/chain {"edges":[{"from":"user:amy@x","to":"agent:bot","label":"任務"}]}']);
  // AI 自動化其他頁的清單是空的;委派沒有後端
  for (const v of ["automations", "automation_runs", "approvals"]) assert.deepEqual(await a.adapter.get("/api/view/" + v), [], v);
  assert.equal(await statusOf(a.adapter.post("/api/tool/dispatch_delegate", {})), 404);
});

test("Issue:垃圾桶、還原、永久刪除、接受與退回走核心路由", async () => {
  const a = make("a", { "/api/orgs/a/issues?deleted=1": [{ id: "1", title: "t", deletedAt: "x" }] });
  const trash = (await a.adapter.post("/api/action/issue_trash", {})).data as any[];
  assert.deepEqual(trash.map((i) => [i.id, i.labels]), [["1", []]]);
  for (const [name, write] of [["issue_delete", true], ["issue_restore", true], ["issue_purge", true], ["issue_accept", true]] as const)
    assert.equal((await a.adapter.post("/api/action/" + name, { id: "ISS-1" })).write, write, name);
  await a.adapter.post("/api/action/issue_accept", { id: "ISS-1", release: true });
  assert.deepEqual(a.calls.filter((c) => c.startsWith("POST")), [
    "POST /api/orgs/a/issues/ISS-1/delete {}", "POST /api/orgs/a/issues/ISS-1/restore {}", "POST /api/orgs/a/issues/ISS-1/purge {}",
    "POST /api/orgs/a/issues/ISS-1/accept {}", "POST /api/orgs/a/issues/ISS-1/release {}",
  ]);
});

test("頻道:view 帶我的節點、成員與角色;工具照路由與參數;只有寫入要求重讀", async () => {
  const a = make("a", {
    "/api/orgs/a/channels": [{ id: "C-1", name: "g", unread: 2 }, { id: "C-2", name: "h", members: ["user:amy@x"] }],
    "/api/orgs/a/actors?kind=user": [{ handle: "amy@x", name: "Amy" }, { handle: "bob@x", name: "" }],
    "/api/orgs/a/agents": [{ id: "bot" }],
    "/api/orgs/a/channels/C-1/messages?since=M-3&limit=200": { messages: null, hasMore: false },
  });
  const v = (await a.adapter.get("/api/view/channels")) as any;
  assert.equal(v.me, "user:amy@x");
  assert.deepEqual(v.channels.map((c: any) => [c.id, c.unread, c.members]), [["C-1", 2, []], ["C-2", 0, ["user:amy@x"]]]);
  assert.deepEqual(v.members, [{ email: "amy@x", name: "Amy", role: "" }, { email: "bob@x", name: "bob@x", role: "" }]);
  assert.deepEqual(v.agents, [{ id: "bot" }]);
  assert.deepEqual(await a.adapter.get("/api/view/badges"), { channels: 2 });

  const page = (await a.adapter.post("/api/action/channel_messages", { id: "C-1", since: "M-3", limit: 200 })).data;
  assert.deepEqual(page, { messages: [], hasMore: false });
  const w = make("a");
  await w.adapter.post("/api/action/channel_create", { name: "n", topic: "t", members: ["user:b@x"], as: "agent:bot" });
  await w.adapter.post("/api/action/channel_create", { name: "對話", issueId: "ISS-1", members: ["agent:bot"] });
  await w.adapter.post("/api/action/channel_update", { id: "C-1", name: "n2", topic: "" });
  await w.adapter.post("/api/action/channel_members", { id: "C-1", add: ["user:b@x"], remove: [] });
  await w.adapter.post("/api/action/channel_post", { id: "C-1", text: "hi" });
  const read = await w.adapter.post("/api/action/channel_read", { id: "C-1", upTo: "M-4" });
  assert.equal(read.write, true);
  assert.deepEqual(w.calls.filter((c) => c.startsWith("POST")), [
    'POST /api/orgs/a/channels {"name":"n","topic":"t","members":["user:b@x"]}',
    'POST /api/orgs/a/channels {"name":"對話","issueId":"ISS-1","members":["agent:bot"]}',
    'POST /api/orgs/a/channels/C-1 {"name":"n2","topic":""}',
    'POST /api/orgs/a/channels/C-1/members {"add":["user:b@x"],"remove":[]}',
    'POST /api/orgs/a/channels/C-1/messages {"text":"hi"}',
    'POST /api/orgs/a/channels/C-1/read {"upTo":"M-4"}',
  ]);
  assert.equal((await a.adapter.post("/api/action/channel_messages", { id: "C-1", before: "M-3", limit: 50 })).write, false);
  assert.ok(a.calls.includes("GET /api/orgs/a/channels/C-1/messages?before=M-3&limit=50"));
});

test("事件:清單補空陣列;宣告、更新、註記照路由與參數改名;告警等沒有後端的清單是空的", async () => {
  const a = make("a", { "/api/orgs/a/incidents": [{ id: "INC-1", status: "resolved" }, { id: "INC-2", status: "investigating", timeline: [{ id: "e" }] }] });
  const list = (await a.adapter.get("/api/view/incidents")) as any[];
  assert.deepEqual(list[0], { id: "INC-1", status: "resolved", services: [], timeline: [], followUps: [] });
  assert.equal(list[1].timeline.length, 1);
  assert.deepEqual(await a.adapter.get("/api/view/badges"), { incidents: 1 });
  for (const v of ["alerts", "services", "on_call", "work_items"]) assert.deepEqual(await a.adapter.get("/api/view/" + v), [], v);

  const w = make("a");
  const decl = await w.adapter.post("/api/tool/incident_declare", { title: "t", sev: 2, impact: "i", commander: "", services: ["s"], alert_ids: ["x"] });
  assert.equal(decl.write, true);
  await w.adapter.post("/api/tool/incident_update", { incident_id: "INC-1", status: "resolved", note: "n", ai_summary: "sum" });
  await w.adapter.post("/api/action/incident_note", { id: "INC-1", text: "註記" });
  assert.deepEqual(w.calls.filter((c) => c.startsWith("POST")), [
    'POST /api/orgs/a/incidents {"title":"t","sev":2,"impact":"i","commander":"","services":["s"]}',
    'POST /api/orgs/a/incidents/INC-1 {"status":"resolved","note":"n","aiSummary":"sum"}',
    'POST /api/orgs/a/incidents/INC-1 {"note":"註記"}',
  ]);
  assert.equal(await statusOf(w.adapter.post("/api/tool/work_item_create", {})), 404);
});

test("徽章:某一頁讀不到不影響其他頁", async () => {
  const a = make("a", { "/api/orgs/a/channels": new ApiError("功能關閉", 403), "/api/orgs/a/incidents": [{ id: "INC-1", status: "monitoring" }] });
  assert.deepEqual(await a.adapter.get("/api/view/badges"), { incidents: 1 });
});

const I = "/api/orgs/a/integrations";
const CRED_GH = { kind: "github", configured: true, account: "bot", hint: "…abcd", checkedAt: "2026-01-01T00:00:00Z" };
const GH_REPORT = {
  repo: "o/r", info: { id: "O/R", description: "d", defaultBranch: "main", isPrivate: true, url: "https://github.com/O/R", pushedAt: "t" },
  openPulls: [{ repo: "o/r", number: 1, checks: { failure: 1, pending: 0, success: 0, skipped: 0, total: 1 } }, { repo: "o/r", number: 2 }],
  recentRuns: [
    { id: 9, repo: "o/r", branch: "dev", status: "completed", conclusion: "failure", workflow: "ci" },
    { id: 8, repo: "o/r", branch: "main", status: "completed", conclusion: "timed_out", workflow: "ci", sha: "s", url: "u", createdAt: "c" },
  ],
  failedRuns: 2,
};
const GL_OV = {
  fetchedAt: "t", errors: { "g/bad": "not found" }, rateLimited: true,
  projects: [{ key: "g/p", path: "g/p", defaultBranch: "main", url: "gu", visibility: "internal", description: "gd" }],
  mrs: [{ project: "g/p", iid: 3, pipeline: { id: 1, status: "failed", url: "" } }],
  pipelines: [{ project: "g/p", id: 5, iid: 0, ref: "main", status: "running", source: "merge_request_event", sha: "x", url: "pu", createdAt: "pc" }, { project: "g/p", id: 4, iid: 2, ref: "dev", status: "failed", source: "push" }],
};
const github = (extra: Record<string, unknown> = {}) => ({
  [I + "/credentials"]: [CRED_GH], [I + "/github"]: { repos: ["o/r"], saved: true },
  [I + "/github/overview"]: { fetchedAt: "t", repos: [GH_REPORT], rateLimited: false }, ...extra,
});

test("CI 狀態翻譯:GitHub 與 GitLab 的原始狀態對到畫面的建置狀態與中文", () => {
  assert.deepEqual(["queued", "in_progress"].map((s) => ghStateLabel(s, null)), ["排隊中", "執行中"]);
  assert.deepEqual(["success", "failure", "cancelled", "skipped", "timed_out", "action_required", "neutral"].map((c) => ghStateLabel("completed", c)),
    ["成功", "失敗", "已取消", "略過", "逾時", "待處理", "neutral"]);
  assert.deepEqual(["success", "startup_failure", "timed_out", "cancelled", "skipped", "neutral"].map((c) => ghBuildState("completed", c)),
    ["success", "failure", "failure", "canceled", "canceled", "other"]);
  assert.equal(ghBuildState("queued"), "running");
  assert.deepEqual(["success", "failed", "canceled", "canceling", "manual", "running", "weird"].map(glBuildState), ["success", "failure", "canceled", "canceled", "other", "running", "other"]);
  assert.equal(glStatusLabel("waiting_for_resource"), "等待資源");
});

test("GitHub:view 形狀同 console,憑證只有狀態;refresh 不是寫入;repo 加減走組織設定", async () => {
  const a = make("b", github({ "/api/orgs/b/integrations/credentials": [CRED_GH], "/api/orgs/b/integrations/github": { repos: ["o/r"] },
    "/api/orgs/b/integrations/github/overview": { fetchedAt: "t", repos: [GH_REPORT], rateLimited: true } }));
  const v = (await a.adapter.get("/api/view/github")) as any;
  assert.deepEqual([v.settings, v.connection, v.loggedIn, v.canEdit, v.orgCredential.account], [{ repos: ["o/r"], connection: "" }, null, true, true, "bot"]);
  assert.deepEqual([v.snapshot.pulls.length, v.snapshot.runs.length, v.snapshot.fetchedAt, v.snapshot.busy], [2, 2, "t", false]);
  assert.ok(/GitHub/.test(v.snapshot.error)); // 限流:用既有的錯誤橫幅提醒是舊資料
  assert.ok(!JSON.stringify(v).includes("token"));
  // 沒有憑證:不讀 overview
  const none = make("b", { "/api/orgs/b/integrations/github": { repos: ["o/r"] } });
  assert.equal(((await none.adapter.get("/api/view/github")) as any).loggedIn, false);
  assert.ok(!none.calls.some((c) => c.includes("overview")));
  // 讀取
  const r = make("a", github({
    [I + "/github/runs/7/jobs?repo=o%2Fr"]: [{ id: 1 }], [I + "/github/jobs/9/log?repo=o%2Fr"]: { tail: "last lines" },
    [I + "/github/pull?repo=o%2Fr&number=2"]: { pull: { number: 2 }, files: [] },
  }));
  assert.deepEqual((await r.adapter.post("/api/action/github_jobs", { repo: "o/r", run: 7 })).data, [{ id: 1 }]);
  const log = await r.adapter.post("/api/action/github_job_log", { repo: "o/r", job: 9 });
  assert.deepEqual([log.data, log.write], ["last lines", false]);
  assert.equal(((await r.adapter.post("/api/action/github_pull", { repo: "o/r", number: 2 })).data as any).pull.number, 2);
  const refresh = await r.adapter.post("/api/action/github_refresh", {});
  assert.equal(refresh.write, false);
  assert.ok(r.calls.includes("GET " + I + "/github/overview?refresh=1"));
  assert.equal((await r.adapter.get("/api/view/github") && r.calls.filter((c) => c === "GET " + I + "/github/overview").length), 1);
  // 寫入
  assert.equal((await r.adapter.post("/api/action/github_add_repo", { repo: "x/y" })).write, true);
  assert.equal((await r.adapter.post("/api/action/github_remove_repo", { repo: "x/y" })).write, true);
  assert.deepEqual(r.calls.filter((c) => c.startsWith("POST")), [`POST ${I}/github {"add":["x/y"]}`, `POST ${I}/github {"remove":["x/y"]}`]);
  // 憑證設定、匯入、連線登入沒有後端
  for (const n of ["github_ensure_connection", "connection_login", "connection_bearer", "connection_secret"]) assert.equal(await statusOf(r.adapter.post("/api/action/" + n, {})), 404, n);
  assert.ok(!r.calls.some((c) => c.includes("/credentials/") || c.includes("/import")));
});

test("GitLab:狀態補中文與 isFailure;設定只送網址;專案加減", async () => {
  const a = make("a", {
    [I + "/credentials"]: [{ kind: "gitlab", configured: true, account: "glbot" }], [I + "/gitlab"]: { baseUrl: "https://gl.example", projects: ["g/p"] },
    [I + "/gitlab/overview"]: GL_OV,
    [I + "/gitlab/pipelines/5/jobs?project=g%2Fp"]: { jobs: [{ id: 1, status: "failed", allowFailure: true }, { id: 2, status: "failed" }], stages: ["t"] },
    [I + "/gitlab/jobs/2/log?project=g%2Fp&lines=150"]: { tail: "x" }, [I + "/gitlab/mr?project=g%2Fp&iid=3"]: { mr: { iid: 3 } },
  });
  const v = (await a.adapter.get("/api/view/gitlab")) as any;
  assert.deepEqual([v.configured, v.loggedIn, v.baseURL, v.insecure, v.connection], [true, true, "https://gl.example", false, null]);
  const [p5, p4] = v.snapshot.pipelines;
  assert.deepEqual([p5.statusLabel, p5.sourceLabel, p5.isRunning, p5.isFailure, p4.isFailure], ["執行中", "MR", true, false, true]);
  assert.equal(v.snapshot.mrs[0].pipelineLabel, "失敗");
  assert.deepEqual(v.snapshot.errors, { "g/bad": "not found" });
  const jobs = (await a.adapter.post("/api/action/gitlab_jobs", { project: "g/p", pipeline: 5 })).data as any;
  assert.deepEqual(jobs.jobs.map((j: any) => [j.statusLabel, j.isFailure]), [["失敗", false], ["失敗", true]]);
  assert.deepEqual((await a.adapter.post("/api/action/gitlab_job_log", { project: "g/p", job: 2, lines: 150 })).data, { tail: "x" });
  assert.equal(((await a.adapter.post("/api/action/gitlab_mr", { project: "g/p", iid: 3 })).data as any).mr.iid, 3);
  assert.equal((await a.adapter.post("/api/action/gitlab_refresh", {})).write, false);
  for (const n of ["gitlab_settings", "gitlab_add_project", "gitlab_remove_project"]) assert.equal((await a.adapter.post("/api/action/" + n, { baseURL: "https://x", caCert: "/ca", insecure: true, project: "q" })).write, true, n);
  assert.deepEqual(a.calls.filter((c) => c.startsWith("POST")), [`POST ${I}/gitlab {"baseUrl":"https://x"}`, `POST ${I}/gitlab {"add":["q"]}`, `POST ${I}/gitlab {"remove":["q"]}`]);
  // 沒有網址:不算登入
  const nourl = make("a", { [I + "/credentials"]: [{ kind: "gitlab", configured: true }], [I + "/gitlab"]: { baseUrl: "", projects: ["g/p"] } });
  assert.deepEqual(((await nourl.adapter.get("/api/view/gitlab")) as any).loggedIn, false);
});

test("code_repos:GitHub 與 GitLab 合成一張清單(最近建置、PR/MR 數、失敗數),refresh 兩邊都重讀", async () => {
  const reply = {
    ...github(), [I + "/gitlab"]: { baseUrl: "https://gl.example", projects: ["g/p", "g/bad"] }, [I + "/gitlab/overview"]: GL_OV,
    [I + "/credentials"]: [CRED_GH, { kind: "gitlab", configured: true, account: "glbot" }],
  };
  const a = make("a", reply);
  const v = (await a.adapter.get("/api/view/code_repos")) as any;
  assert.deepEqual([v.github.loggedIn, v.github.account, v.github.tracked, v.gitlab.configured, v.gitlab.tracked, v.gitlab.baseURL], [true, "bot", 1, true, 2, "https://gl.example"]);
  assert.equal(a.calls.filter((c) => c.endsWith("/integrations/credentials")).length, 1);
  const [gh, gl, bad] = v.repos;
  assert.deepEqual([gh.platform, gh.key, gh.visibility, gh.defaultBranch, gh.openPulls, gh.failingPulls, gh.failedRuns, gh.loaded],
    ["github", "o/r", "private", "main", 2, 1, 2, true]);
  assert.deepEqual([gh.lastBuild.id, gh.lastBuild.state, gh.lastBuild.status, gh.lastBuild.label, gh.lastBuild.title], [8, "failure", "timed_out", "逾時", "ci"]);
  assert.deepEqual([gl.platform, gl.name, gl.openPulls, gl.failingPulls, gl.failedRuns, gl.lastBuild.state, gl.lastBuild.label, gl.lastBuild.title],
    ["gitlab", "g/p", 1, 1, 1, "running", "執行中", "Pipeline #5"]);
  assert.deepEqual([bad.loaded, bad.error, bad.lastBuild], [false, "not found", null]);
  const r = await a.adapter.post("/api/action/code_repos_refresh", {});
  assert.equal(r.write, false);
  assert.ok(a.calls.includes("GET " + I + "/github/overview?refresh=1") && a.calls.includes("GET " + I + "/gitlab/overview?refresh=1"));
  // 兩邊都沒設定:清單空、不讀 overview
  const none = make("a", {});
  const e = (await none.adapter.get("/api/view/code_repos")) as any;
  assert.deepEqual([e.repos, e.github.loggedIn, e.gitlab.configured], [[], false, false]);
});

test("system view:能力清單只開 repos、gcp", async () => {
  setCapabilities({ sections: ["development", "infrastructure", "settings"], devTabs: ["board", "issues", "decisions", "repos"], tabs: { infrastructure: ["gcp"], settings: ["repos"] } });
  assert.ok(backendHas("development.repos") && backendHas("infrastructure.gcp") && backendHas("settings") && backendHas("settings.repos"));
  for (const k of ["infrastructure.services", "infrastructure.servers", "infrastructure.map", "development.pulls", "development.overview"]) assert.ok(!backendHas(k), k);
  for (const t of ["orgs", "features", "auth", "integrations", "connections", "team", "ai", "general", "members"]) assert.ok(!backendHas("settings." + t), t);
  assert.deepEqual(backendDevTabs(["overview", "board", "pulls", "repos"]), ["board", "repos"]);
  setCapabilities(undefined);
  // console:全部都有
  assert.ok(backendHas("settings.connections") && backendHas("infrastructure.servers"));
});

test("圖表渲染:diagram_svg 與舊的 wireframe_svg 都打 diagram/render;不是寫入;核心的錯誤照丟", async () => {
  const R = "/api/orgs/b/diagram/render";
  const a = make("b", { [R]: { svg: "<svg/>", width: 1, height: 2, warnings: [] } });
  const d = await a.adapter.post("/api/action/diagram_svg", { kind: "flowchart", spec: "graph TD\nA-->B", junk: 1 });
  assert.deepEqual([d.write, (d.data as any).svg], [false, "<svg/>"]);
  await a.adapter.post("/api/action/wireframe_svg", { spec: { root: {} } });
  assert.deepEqual(a.calls.filter((c) => c.startsWith("POST")), [
    `POST ${R} {"kind":"flowchart","spec":"graph TD\\nA-->B"}`,
    `POST ${R} {"kind":"wireframe","spec":{"root":{}}}`,
  ]);
  const bad = make("b", { [R]: new ApiError("不是這個組織的成員", 403) });
  assert.equal(await statusOf(bad.adapter.post("/api/action/diagram_svg", { kind: "wireframe", spec: "x" })), 403);
});

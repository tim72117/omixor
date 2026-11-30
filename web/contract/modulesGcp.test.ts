// plugin gcp(src/modules/gcp):view / action → 核心 REST 的轉換(原本在 serverAdapter.test.ts)
import { test } from "node:test";
import assert from "node:assert/strict";
import { make } from "./serverHarness.ts";
import gcp from "../src/modules/gcp/index.ts";
import { setPlugins } from "../src/modules/registry.ts";

const I = "/api/orgs/a/integrations";
setPlugins([gcp]);

test("GCP:view 帶設定與概況(限流提醒、ADC 不需要組織憑證);動作的路由與參數;設定是寫入", async () => {
  const st = { project: "proj-one", region: "asia-east1", services: ["api"], jobs: [], auth: "service_account" };
  const a = make("b", {
    "/api/orgs/b/integrations/credentials": [{ kind: "gcp", configured: true, account: "sa@p.iam" }], "/api/orgs/b/integrations/gcp/settings": st,
    "/api/orgs/b/integrations/gcp/overview": { services: [{ id: "api" }], jobs: [], fetchedAt: "t", stale: true, rateLimited: true },
    "/api/orgs/b/integrations/gcp/revisions?service=api": [{ id: "r1" }], "/api/orgs/b/integrations/gcp/executions?job=j": [{ id: "e1" }],
    "/api/orgs/b/integrations/gcp/logs?service=api&severity=ERROR&hours=24&limit=100": [{ id: "l" }],
    "/api/orgs/b/integrations/gcp/metrics?service=api&hours=6": { requests: [], totals: {} },
  });
  const v = (await a.adapter.get("/api/view/gcp")) as any;
  assert.deepEqual([v.loggedIn, v.configured, v.canEdit, v.state.account, v.snapshot.services.length, v.connection], [true, true, true, "sa@p.iam", 1, null]);
  assert.ok(/GCP/.test(v.snapshot.error));
  assert.deepEqual((await a.adapter.post("/api/action/gcp_revisions", { service: "api" })).data, [{ id: "r1" }]);
  assert.deepEqual((await a.adapter.post("/api/action/gcp_executions", { job: "j" })).data, [{ id: "e1" }]);
  assert.deepEqual((await a.adapter.post("/api/action/gcp_logs", { service: "api", severity: "ERROR", hours: 24, limit: 100 })).data, [{ id: "l" }]);
  assert.equal((await a.adapter.post("/api/action/gcp_metrics", { service: "api", hours: 6 })).write, false);
  assert.equal((await a.adapter.post("/api/action/gcp_refresh", {})).write, false);
  assert.ok(a.calls.includes("GET /api/orgs/b/integrations/gcp/overview?refresh=1"));
  const save = await a.adapter.post("/api/action/gcp_settings", { project: "p2", region: "r", services: ["s"], jobs: [], junk: 1 });
  assert.equal(save.write, true);
  assert.deepEqual(a.calls.filter((c) => c.startsWith("POST")), ['POST /api/orgs/b/integrations/gcp/settings {"project":"p2","region":"r","services":["s"],"jobs":[]}']);
  // ADC:沒有組織憑證也算已連上;成員(a 組織)canEdit = false
  const adc = make("a", { [I + "/gcp/settings"]: { ...st, auth: "adc" }, [I + "/gcp/overview"]: { services: [], jobs: [], fetchedAt: "t" } });
  const d = (await adc.adapter.get("/api/view/gcp")) as any;
  assert.deepEqual([d.loggedIn, d.canEdit, d.snapshot.error], [true, false, null]);
  // 沒設定專案:不讀 overview
  const empty = make("a", { [I + "/gcp/settings"]: { project: "", region: "asia-east1", auth: "service_account" } });
  assert.equal(((await empty.adapter.get("/api/view/gcp")) as any).configured, false);
  assert.ok(!empty.calls.some((c) => c.includes("gcp/overview")));
});

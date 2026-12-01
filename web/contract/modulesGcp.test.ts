// plugin gcp(src/modules/gcp/api.ts):→ 核心 REST
import { test } from "node:test";
import assert from "node:assert/strict";
import { make } from "./serverHarness.ts";
import { gcpData, gcpExecutions, gcpLogs, gcpMetrics, gcpRevisions, refreshGcp, saveGcpSettings } from "../src/modules/gcp/api.ts";

const I = "/api/orgs/a/integrations";

test("GCP:帶設定與概況(限流提醒、ADC 不需要組織憑證);路由與參數;設定是寫入", async () => {
  const st = { project: "proj-one", region: "asia-east1", services: ["api"], jobs: [], auth: "service_account" };
  const a = make("b", {
    "/api/orgs/b/integrations/credentials": [{ kind: "gcp", configured: true, account: "sa@p.iam" }], "/api/orgs/b/integrations/gcp/settings": st,
    "/api/orgs/b/integrations/gcp/overview": { services: [{ id: "api" }], jobs: [], fetchedAt: "t", stale: true, rateLimited: true },
    "/api/orgs/b/integrations/gcp/revisions?service=api": [{ id: "r1" }], "/api/orgs/b/integrations/gcp/executions?job=j": [{ id: "e1" }],
    "/api/orgs/b/integrations/gcp/logs?service=api&severity=ERROR&hours=24&limit=100": [{ id: "l" }],
    "/api/orgs/b/integrations/gcp/metrics?service=api&hours=6": { requests: [], totals: {} },
  });
  const v = await gcpData();
  assert.deepEqual([v.loggedIn, v.configured, v.canEdit, v.account, v.snapshot.services.length], [true, true, true, "sa@p.iam", 1]);
  assert.ok(/GCP/.test(v.snapshot.error!));
  assert.deepEqual(await gcpRevisions("api"), [{ id: "r1" }] as any);
  assert.deepEqual(await gcpExecutions("j"), [{ id: "e1" }] as any);
  assert.deepEqual(await gcpLogs({ service: "api", severity: "ERROR", hours: 24, limit: 100 }), [{ id: "l" }] as any);
  await gcpMetrics("api", 6);
  assert.equal(a.writes(), 0);
  await refreshGcp();
  assert.equal(a.writes(), 1); // 伺服器讀到新資料,畫面要重讀
  assert.ok(a.calls.includes("GET /api/orgs/b/integrations/gcp/overview?refresh=1"));
  await saveGcpSettings({ project: "p2", region: "r", services: ["s"], jobs: [], junk: 1 } as any);
  assert.equal(a.writes(), 2);
  assert.deepEqual(a.posts(), ['POST /api/orgs/b/integrations/gcp/settings {"project":"p2","region":"r","services":["s"],"jobs":[]}']);
  // ADC:沒有組織憑證也算已連上;成員(a 組織)canEdit = false
  make("a", { [I + "/gcp/settings"]: { ...st, auth: "adc" }, [I + "/gcp/overview"]: { services: [], jobs: [], fetchedAt: "t" } });
  const d = await gcpData();
  assert.deepEqual([d.loggedIn, d.canEdit, d.snapshot.error], [true, false, null]);
  // 沒設定專案:不讀 overview
  const empty = make("a", { [I + "/gcp/settings"]: { project: "", region: "asia-east1", auth: "service_account" } });
  assert.equal((await gcpData()).configured, false);
  assert.ok(!empty.calls.some((c) => c.includes("gcp/overview")));
});

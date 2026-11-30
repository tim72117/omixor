// 瀏覽器授權(使用 GitHub / GitLab / Google 登入):view 的欄位、動作的路由、應用程式憑證、授權網址檢查
import { test } from "node:test";
import assert from "node:assert/strict";
import { appCredentialJSON, authorizeURL, connectResultText } from "../src/server/connect.ts";
import { credentialBody } from "../src/server/credentials.ts";
import { make, statusOf } from "./serverHarness.ts";

const I = "/api/orgs/b/integrations";
const status = { available: true, redirectUri: "https://example.test/api/integrations/github/oauth/callback", pending: false, junk: "x" };

test("view:組織管理員多了授權狀態與應用程式憑證;成員沒有;讀不到就不加", async () => {
  const creds = [{ kind: "github_app", configured: true, account: "client Iv23", clientSecret: "LEAK" }, { kind: "github", method: "oauth", configured: true, account: "octo", needsReauth: true }];
  const a = make("b", { [I + "/credentials"]: creds, [I + "/connect/github"]: status });
  const v = (await a.adapter.get("/api/view/github")) as any;
  assert.deepEqual(v.login, { available: true, redirectUri: status.redirectUri, pending: false });
  assert.equal(v.appCredential.account, "client Iv23");
  assert.equal(v.orgCredential.needsReauth, true);
  const member = make("a", {});
  const m = (await member.adapter.get("/api/view/github")) as any;
  assert.equal(m.login, undefined);
  assert.ok(!member.calls.some((c) => c.includes("/connect/")));
  const old = (await make("b", {}).adapter.get("/api/view/gitlab")) as any;
  assert.equal(old.login, undefined);
});

test("開始與完成的路由;只有完成是寫入;不認得的種類 400", async () => {
  const a = make("b", { [I + "/connect/gcp"]: { result: { url: "u" } } });
  const start = await a.adapter.post("/api/action/org_connect_start", { kind: "gcp" });
  assert.equal(start.write, false);
  const finish = await a.adapter.post("/api/action/org_connect_finish", { kind: "gcp" });
  assert.equal(finish.write, true);
  assert.deepEqual(finish.data, {});
  assert.deepEqual(a.calls.filter((c) => c.startsWith("POST")), [`POST ${I}/connect/gcp {}`, `POST ${I}/connect/gcp/finish {}`]);
  assert.equal(await statusOf(a.adapter.post("/api/action/org_connect_start", { kind: "../x" })), 400);
});

test("應用程式憑證的內容與授權網址檢查", () => {
  const json = appCredentialJSON("gitlab", " id ", " secret ", " https://git.test ");
  assert.equal(json, '{"clientId":"id","clientSecret":"secret","baseUrl":"https://git.test"}');
  assert.equal(appCredentialJSON("github", "i", "s", "https://ignored"), '{"clientId":"i","clientSecret":"s"}');
  assert.deepEqual(credentialBody("gitlab_app", { serviceAccountJson: json }), { method: "client_secret", serviceAccountJson: json });
  assert.ok(authorizeURL("github", "https://github.com/login/oauth/authorize?a=1"));
  assert.ok(authorizeURL("gcp", "https://accounts.google.com/o/oauth2/v2/auth?a=1"));
  assert.ok(authorizeURL("gitlab", "https://git.test/oauth/authorize?a=1", "https://git.test/"));
  assert.ok(authorizeURL("gitlab", "https://gitlab.com/oauth/authorize?a=1"));
  assert.throws(() => authorizeURL("gitlab", "https://evil.test/oauth/authorize?a=1", "https://git.test"));
  assert.throws(() => authorizeURL("github", "https://github.com.evil.test/login/oauth/authorize?a=1"));
  assert.throws(() => authorizeURL("gitlab", "http://git.test/oauth/authorize?a=1", "http://git.test"));
  assert.equal(connectResultText("GitHub", "ok"), undefined);
  assert.ok(/GitHub 登入被取消/.test(connectResultText("GitHub", "denied")!));
});

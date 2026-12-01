// 瀏覽器授權(使用 GitHub / GitLab / Google 登入):各平台資料的授權欄位、開始與完成的路由、應用程式憑證、授權網址檢查
import { test } from "node:test";
import assert from "node:assert/strict";
import { appCredentialJSON, authorizeURL, connectResultText, finishConnect, startConnect, withConnect } from "../src/server/connect.ts";
import { githubView } from "../src/server/github.ts";
import { gitlabView } from "../src/server/gitlab.ts";
import { credentialBody } from "../src/server/credentials.ts";
import { make, statusOf } from "./serverHarness.ts";

const I = "/api/orgs/b/integrations";
const status = { available: true, redirectUri: "https://example.test/api/integrations/github/oauth/callback", pending: false, junk: "x" };

test("組織管理員多了授權狀態與應用程式憑證;成員沒有;讀不到就不加", async () => {
  const creds = [{ kind: "github_app", configured: true, account: "client Iv23", clientSecret: "LEAK" }, { kind: "github", method: "oauth", configured: true, account: "octo", needsReauth: true }];
  make("b", { [I + "/credentials"]: creds, [I + "/connect/github"]: status });
  const v = await withConnect("github", githubView());
  assert.deepEqual(v.login, { available: true, redirectUri: status.redirectUri, pending: false });
  assert.equal(v.appCredential!.account, "client Iv23");
  assert.equal(v.orgCredential.needsReauth, true);
  const member = make("a", {});
  assert.equal((await withConnect("github", githubView())).login, undefined);
  assert.ok(!member.calls.some((c) => c.includes("/connect/")));
  make("b", {});
  assert.equal((await withConnect("gitlab", gitlabView())).login, undefined);
});

test("開始與完成的路由;只有完成是寫入;不認得的種類 400", async () => {
  const a = make("b", { [I + "/connect/gcp"]: { url: "u" } });
  assert.deepEqual(await startConnect("gcp"), { url: "u" });
  assert.equal(a.writes(), 0);
  await finishConnect("gcp");
  assert.equal(a.writes(), 1);
  assert.deepEqual(a.posts(), [`POST ${I}/connect/gcp {}`, `POST ${I}/connect/gcp/finish {}`]);
  assert.equal(await statusOf(startConnect("../x" as any)), 400);
  assert.equal(a.posts().length, 2);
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

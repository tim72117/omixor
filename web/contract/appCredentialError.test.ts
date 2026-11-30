// 登入用應用程式(client id、secret)填錯時,畫面要看到中文說明,不是核心給 API 呼叫端的英文與 JSON 格式。
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { make } from "./serverHarness.ts";
import { ApiError } from "../src/lib/http.ts";
import { APP_ERRORS } from "../src/server/credentials.ts";

const URL_ = "/api/orgs/b/integrations/credentials/github_app";

test("應用程式憑證格式錯誤:換成中文說明,狀態碼保留", async () => {
  const err = new ApiError('the credential must be JSON like {"clientId":"…"} (x)', 400, { code: "oauthAppInvalid", reason: "githubApp" });
  const got = await make("b", { [URL_]: err }).adapter.post("/api/action/org_credential_set", { kind: "github_app", serviceAccountJson: "{}" }).then(() => undefined, (e: any) => e);
  assert.deepEqual([got.message, got.status], [APP_ERRORS.githubApp, 400]);
  assert.ok(!got.message.includes("JSON"));
});

test("核心的每一種 reason 都有中文說明", () => {
  const go = readFileSync(new URL("../../core/modules/integrations/oauth_app.go", import.meta.url), "utf8");
  const reasons = [...go.matchAll(/\bbad\("([A-Za-z]+)",/g)].map((m) => m[1]);
  assert.ok(reasons.length >= 5, "沒掃到 reason");
  assert.deepEqual(reasons.filter((r) => !APP_ERRORS[r]), []);
});

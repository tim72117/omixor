// 組織憑證的寫入(org_credential_*)與 Issue 表單的倉庫候選(issue_repos)
import { test } from "node:test";
import assert from "node:assert/strict";
import { credentialBody, credentialErrorText } from "../src/server/credentials.ts";
import { usedRepos } from "../src/server/issueRepos.ts";
import { ApiError } from "../src/lib/http.ts";
import { make, statusOf } from "./serverHarness.ts";

const CRED = "/api/orgs/b/integrations/credentials";
/** 核心的狀態回應;故意夾帶不該有的欄位,確認 adapter 只留狀態 */
const STATUS = { kind: "github", method: "pat", configured: true, account: "bot", hint: "cdef", checkedAt: "t", token: "ghp_LEAK", serviceAccountJson: "LEAK" };

test("設定憑證:GitHub、GitLab 送 PAT,GCP 送金鑰字串;只回狀態;是寫入", async () => {
  const a = make("b", { [CRED + "/github"]: STATUS, [CRED + "/gitlab"]: { ...STATUS, kind: "gitlab" }, [CRED + "/gcp"]: { ...STATUS, kind: "gcp" } });
  const r = await a.adapter.post("/api/action/org_credential_set", { kind: "github", token: "  ghp_x  ", serviceAccountJson: "ignored" });
  assert.equal(r.write, true);
  assert.deepEqual(r.data, { kind: "github", method: "pat", configured: true, account: "bot", hint: "cdef", checkedAt: "t" });
  assert.ok(!JSON.stringify(r).includes("LEAK"));
  assert.ok(a.calls.includes(`POST ${CRED}/github {"method":"pat","token":"ghp_x"}`));
  await a.adapter.post("/api/action/org_credential_set", { kind: "gitlab", token: "glpat-y" });
  assert.ok(a.calls.includes(`POST ${CRED}/gitlab {"method":"pat","token":"glpat-y"}`));
  await a.adapter.post("/api/action/org_credential_set", { kind: "gcp", serviceAccountJson: '{"type":"service_account"}', token: "ignored" });
  assert.ok(a.calls.includes(`POST ${CRED}/gcp {"method":"service_account","serviceAccountJson":"{\\"type\\":\\"service_account\\"}"}`));
  assert.deepEqual(credentialBody("github", { token: "t", serviceAccountJson: "x" }), { method: "pat", token: "t" });
});

test("刪除與重新驗證:路由、只回狀態、是寫入;不認得的種類 400 不送請求", async () => {
  const a = make("b", { [CRED + "/github/delete"]: { kind: "github", configured: false, token: "LEAK" }, [CRED + "/gcp/test"]: { ...STATUS, kind: "gcp", checkError: "bad" } });
  const del = await a.adapter.post("/api/action/org_credential_delete", { kind: "github" });
  assert.deepEqual([del.write, del.data], [true, { kind: "github", configured: false }]);
  const test = await a.adapter.post("/api/action/org_credential_test", { kind: "gcp" });
  assert.deepEqual([test.write, (test.data as any).checkError, "token" in (test.data as any)], [true, "bad", false]);
  const n = a.calls.length;
  for (const kind of ["", "../x", "aws", undefined]) {
    assert.equal(await statusOf(a.adapter.post("/api/action/org_credential_set", { kind, token: "t" })), 400);
    assert.equal(await statusOf(a.adapter.post("/api/action/org_credential_delete", { kind })), 400);
  }
  assert.equal(a.calls.length, n);
});

test("核心拒絕時錯誤照丟:沒有金鑰 503 有清楚的說明;其他用核心的句子", async () => {
  const noKey = new ApiError("credential storage is unavailable: the server operator must set OMIXOR_SECRET_KEY (32 bytes) first", 503);
  const a = make("b", { [CRED + "/github"]: noKey });
  assert.equal(await statusOf(a.adapter.post("/api/action/org_credential_set", { kind: "github", token: "t" })), 503);
  assert.ok(/OMIXOR_SECRET_KEY.*伺服器管理員/.test(credentialErrorText(noKey)));
  assert.equal(credentialErrorText(new ApiError("github rejected the credential (HTTP 401); nothing was saved", 400)), "github rejected the credential (HTTP 401); nothing was saved");
  assert.ok(/太大/.test(credentialErrorText(new ApiError("request body is too large", 413))));
  assert.equal(credentialErrorText(new ApiError("操作太頻繁,請稍後再試", 429)), "操作太頻繁,請稍後再試");
});

test("issue_repos:組織追蹤的 GitHub repo、GitLab 專案,加上 Issue 用過的(去重);讀不到的那邊是空的", async () => {
  const I = "/api/orgs/b/integrations";
  const a = make("b", {
    [I + "/github"]: { repos: ["o/r", "o/s"] }, [I + "/gitlab"]: { projects: ["g/p"] },
    "/api/orgs/b/issues": [{ repo: "o/r" }, { repo: "O/R" }, { repo: "gitlab:g/x" }, {}],
  });
  assert.deepEqual(await a.adapter.get("/api/view/issue_repos"), { github: ["o/r", "o/s"], gitlab: ["g/p"], used: ["o/r", "gitlab:g/x"] });
  // 沒有程式碼倉庫模組(路由 404)或讀不到:該清單空,表單照用
  const none = make("b", { [I + "/github"]: new ApiError("not found", 404), [I + "/gitlab"]: new ApiError("forbidden", 403), "/api/orgs/b/issues": [{ repo: "a/b" }] });
  assert.deepEqual(await none.adapter.get("/api/view/issue_repos"), { github: [], gitlab: [], used: ["a/b"] });
  assert.deepEqual(usedRepos([]), []);
});

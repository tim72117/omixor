// 未分專案的文件櫃 cabinetContent(組織設定的結構編輯、角色的文件存取範圍)與「沒讀到結構就不能編輯」。
import { test } from "node:test";
import assert from "node:assert/strict";
import { ORGS, make, statusOf } from "./serverHarness.ts";
import { connect } from "../src/server/client.ts";
import { cabinetContent } from "../src/server/cabinet.ts";
import { layoutHint, loadedCabinet } from "../src/sections/cabinet/layoutSource.ts";
import { orgMembers } from "../src/server/members.ts";
import { ApiError } from "../src/lib/http.ts";
import { detailDoc, loadEditBase, saveEdit } from "../src/sections/cabinet/docEdit.ts";

const URL_ = "/api/orgs/b/cabinet";
const layout = [{ id: "docs", label: "文件", path: "", tabs: [] }];

test("cabinetContent:未分專案的結構、文件、版本號", async () => {
  const a = make("b", { [URL_]: { layout, docs: [{ id: "DOC-1", section: "docs" }], layoutVersion: 3 } });
  const v: any = await cabinetContent();
  assert.deepEqual([v.layout, v.layoutVersion, v.docs.map((d: any) => d.tags)], [layout, 3, [[]]]);
  assert.ok(a.calls.includes("GET " + URL_));
  assert.deepEqual(loadedCabinet(v, "")?.layout, layout);
});

test("讀不到或回應沒有結構:丟錯,不當成空結構", async () => {
  make("b", { [URL_]: Object.assign(new Error("x"), { status: 500 }) });
  assert.equal(await statusOf(cabinetContent()), 500);
  make("b", { [URL_]: {} });
  assert.equal(await statusOf(cabinetContent()), 502);
});

test("編輯器:沒讀到、缺版本號、別的專案的結果,都不能編輯", () => {
  assert.equal(loadedCabinet(undefined, ""), undefined);
  assert.equal(loadedCabinet({ docs: [] }, ""), undefined);
  assert.equal(loadedCabinet({ layout }, ""), undefined);
  assert.equal(loadedCabinet({ layout, layoutVersion: 1, project: "PRJ-1" }, ""), undefined);
  assert.equal(loadedCabinet({ layout, layoutVersion: 0 }, "")?.layoutVersion, 0);
});

test("編輯結構只給組織管理員(和核心的 needOrgAdmin 一樣看 myRole),提示文字跟著換", async () => {
  make("b");
  assert.equal((await orgMembers()).canEdit, true);
  make("a");
  assert.equal((await orgMembers()).canEdit, false);
  assert.ok(layoutHint(true).includes("左下「編輯結構」"));
  assert.ok(!layoutHint(false).includes("編輯結構"));
});

const DOC_URL = "/api/orgs/b/docs/DOC-1";
const stored = (body: string, version: string) => ({ id: "DOC-1", title: "t", body, version, tags: [] });
const conflict409 = () => new ApiError("DOC-1 已經被改過", 409);
const posted = (a: ReturnType<typeof make>) => a.posts().map((c) => JSON.parse(c.slice(c.indexOf("{"))));

test("編輯基準是開始編輯那次讀到的版本:之後文件變了,存檔仍送原本的版本", async () => {
  const reply: Record<string, unknown> = { [DOC_URL]: stored("v1", "a1") };
  const a = make("b", reply);
  const base = await loadEditBase("DOC-1");
  reply[DOC_URL] = stored("別人改的", "a2");
  await saveEdit("DOC-1", base, { title: "t", body: "我打的" });
  assert.deepEqual(posted(a), [{ body: "我打的", baseVersion: "a1" }]);
});

test("只送改過的欄位:沒改不送;只改標題不帶內文與版本", async () => {
  const a = make("b");
  const base = { title: "t", body: "v1", version: "a1" };
  assert.equal(await saveEdit("DOC-1", base, { title: "t", body: "v1" }), undefined);
  await saveEdit("DOC-1", base, { title: "t2", body: "v1" });
  assert.deepEqual(posted(a), [{ title: "t2" }]);
});

/** 假伺服器:一份文件,POST 帶的 baseVersion 和目前版本不同就丟 409 */
function docServer(start: { body: string; version: string }) {
  const state = { ...start, posts: [] as any[], fail: undefined as ApiError | undefined };
  connect({
    http: {
      get: async (url) => ({ result: url === "/api/orgs" ? ORGS : stored(state.body, state.version) }),
      post: async (_url, change: any) => {
        state.posts.push(change);
        if (state.fail) throw state.fail;
        if (change.baseVersion && change.baseVersion !== state.version) throw new ApiError("已經被改過", 409);
        state.body = change.body ?? state.body;
        return { result: stored(state.body, state.version) };
      },
      put: async () => ({}),
    },
    org: { selected: () => "b", select: () => {}, reload: () => {} },
    user: () => undefined,
    onWrite: () => {},
  });
  return state;
}

test("409:回最新版本且沒有寫入;確認覆蓋只蓋看過的那一版", async () => {
  const s = docServer({ body: "v1", version: "a1" });
  const base = await loadEditBase("DOC-1");
  Object.assign(s, { body: "別人改的", version: "a2" });
  const text = { title: "t", body: "我打的" };
  const latest = await saveEdit("DOC-1", base, text);
  assert.deepEqual([latest?.body, latest?.version, s.body], ["別人改的", "a2", "別人改的"]);
  // 看完之後又被改:覆蓋仍然擋下,回更新的那一版
  Object.assign(s, { body: "又改了", version: "a3" });
  assert.equal((await saveEdit("DOC-1", base, text, latest!.version))?.version, "a3");
  assert.equal(s.body, "又改了");
  assert.equal(await saveEdit("DOC-1", base, text, "a3"), undefined);
  assert.equal(s.body, "我打的");
});

test("版本沒變的 409 與其他錯誤照丟", async () => {
  const s = docServer({ body: "v1", version: "a1" });
  const base = await loadEditBase("DOC-1");
  for (const status of [409, 403]) {
    s.fail = new ApiError("擋下", status);
    assert.equal(await statusOf(saveEdit("DOC-1", base, { title: "t", body: "x" })), status);
  }
});

test("編輯中的文件從清單消失(刪除、搬走):仍顯示最後一份並標記;沒在編輯就不顯示", () => {
  const a = { ...stored("舊", "a1"), section: "docs" } as any, b = { ...a, id: "DOC-2" };
  const live = { ...a, body: "新" };
  assert.deepEqual(detailDoc([live, b], "DOC-1", undefined), { doc: live, gone: false });
  assert.deepEqual(detailDoc([b], "DOC-1", undefined), { doc: undefined, gone: false });
  assert.deepEqual(detailDoc([live], "DOC-1", a), { doc: live, gone: false });
  // 被別處取消選取(selected 空)或換成別的專案的清單,編輯中的那份還在
  assert.deepEqual(detailDoc([b], undefined, a), { doc: a, gone: true });
  assert.deepEqual(detailDoc([], undefined, a), { doc: a, gone: true });
});

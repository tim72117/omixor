// 組織鏈草稿存檔前的重讀比對(src/sections/automation/chainModel.ts)。
import { test } from "node:test";
import assert from "node:assert/strict";
import { make } from "./serverHarness.ts";
import { CHAIN_CHANGED, sameEdges, saveChainFrom } from "../src/sections/automation/chainModel.ts";

const URL_ = "/api/orgs/b/chain";
const e = (from: string, to: string, label = "") => ({ from, to, label });
const base = [e("user:a@x", "agent:cto"), e("agent:cto", "agent:pm")];

test("sameEdges:順序與顯示用欄位不算,label 改了算", () => {
  assert.ok(sameEdges(base, [{ ...base[1], fromActor: {} } as any, base[0]]));
  assert.ok(!sameEdges(base, [base[0]]));
  assert.ok(!sameEdges(base, [base[0], { ...base[1], label: "目標" }]));
});

test("伺服器的鏈和草稿起點一樣:存檔", async () => {
  const a = make("b", { [URL_]: { edges: base } });
  await saveChainFrom(base, [base[0]]);
  assert.deepEqual(a.posts(), [`POST ${URL_} ${JSON.stringify({ edges: [base[0]] })}`]);
});

test("別人改過:不寫入,說明原因", async () => {
  const a = make("b", { [URL_]: { edges: [...base, e("agent:pm", "agent:qa")] } });
  const message = await saveChainFrom(base, [base[0]]).then(() => "", (x: Error) => x.message);
  assert.equal(message, CHAIN_CHANGED);
  assert.equal(a.writes(), 0);
  assert.deepEqual(a.posts(), []);
});

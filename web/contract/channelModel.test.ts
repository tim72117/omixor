// 頻道設定的差異計算(src/sections/channels/channelModel.ts):以打開當下的頻道為基準。
import { test } from "node:test";
import assert from "node:assert/strict";
import { channelChanges, wantedMembers } from "../src/sections/channels/channelModel.ts";

const base = { name: "n", topic: "t", members: ["user:a@x", "user:b@x"] };
const same = { ...base, extra: "" };

test("沒改任何東西:什麼都不送(別人這段時間的修改不會被蓋掉)", () => {
  assert.deepEqual(channelChanges(base, same), { patch: {}, add: [], remove: [] });
});

test("只送自己改的欄位與成員", () => {
  assert.deepEqual(channelChanges(base, { ...same, topic: " t2 " }).patch, { topic: "t2" });
  assert.deepEqual(channelChanges(base, { ...same, members: ["user:a@x", "agent:c"], extra: "d@x, user:a@x" }),
    { patch: {}, add: ["agent:c", "d@x"], remove: ["user:b@x"] });
});

test("手打的成員:逗號(全半形)或空白分隔", () => {
  assert.deepEqual(wantedMembers(["a"], " b,c,  d "), ["a", "b", "c", "d"]);
});

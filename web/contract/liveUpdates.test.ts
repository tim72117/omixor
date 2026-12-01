// 即時更新(lib/liveUpdates.ts):連線、重連、節流、退回輪詢;以及動態頁走的 REST。
import { test } from "node:test";
import assert from "node:assert/strict";
import { createLiveUpdates, type EventSourceLike } from "../src/lib/liveUpdates.ts";
import { activityPage } from "../src/server/activity.ts";
import { make } from "./serverHarness.ts";

function setup() {
  let at = 0;
  let want: string | undefined = "/a";
  let changes = 0;
  const timers: { at: number; f: () => void; off?: boolean }[] = [];
  const opened: (EventSourceLike & { url: string; closed: boolean; emit: (type: string) => void })[] = [];
  const live = createLiveUpdates({
    url: () => want,
    open: (url) => {
      const on: Record<string, () => void> = {};
      const s = {
        url, closed: false, readyState: 1,
        addEventListener: (type: string, f: () => void) => { on[type] = f; },
        close() { this.closed = true; },
        emit: (type: string) => on[type]?.(),
      };
      opened.push(s);
      return s;
    },
    onChange: () => { changes++; },
    now: () => at,
    later: (f, ms) => { const t = { at: at + ms, f }; timers.push(t); return t; },
    cancel: (t) => { (t as { off?: boolean }).off = true; },
    minGapMs: 1000, retryMs: 5000,
  });
  const advance = (ms: number) => {
    at += ms;
    for (const t of timers) if (!t.off && t.at <= at) { t.off = true; t.f(); }
  };
  return { live, opened, advance, setWant: (u: string | undefined) => { want = u; }, changes: () => changes };
}

test("收到 change 重讀,短時間內合併", () => {
  const e = setup();
  e.live.sync();
  assert.equal(e.live.healthy(), false);
  e.opened[0].emit("ready");
  assert.equal(e.live.healthy(), true);
  e.opened[0].emit("change");
  e.opened[0].emit("change");
  e.opened[0].emit("change");
  assert.equal(e.changes(), 1);
  e.advance(1000);
  assert.equal(e.changes(), 2);
});

test("網址變了換連線,不要連時關掉", () => {
  const e = setup();
  e.live.sync();
  e.setWant("/b");
  e.live.sync();
  assert.ok(e.opened[0].closed);
  assert.equal(e.opened[1].url, "/b");
  e.opened[0].emit("change"); // 舊連線晚到的事件不算
  assert.equal(e.changes(), 0);
  e.setWant(undefined);
  e.live.sync();
  assert.ok(e.opened[1].closed);
  assert.equal(e.live.healthy(), false);
});

test("被拒絕或送 end:退回輪詢,過一陣子才再連", () => {
  for (const type of ["error", "end"]) {
    const e = setup();
    e.live.sync();
    e.opened[0].emit("ready");
    e.opened[0].readyState = 2;
    e.opened[0].emit(type);
    assert.equal(e.live.healthy(), false);
    e.live.sync();
    assert.equal(e.opened.length, 1);
    e.advance(5000);
    e.live.sync();
    assert.equal(e.opened.length, 2);
  }
});

test("連續斷線時 healthy 是 false", () => {
  const e = setup();
  e.live.sync();
  e.opened[0].emit("ready");
  e.opened[0].readyState = 0;
  e.opened[0].emit("error");
  assert.equal(e.live.healthy(), true); // 伺服器定時關一次是正常的
  e.opened[0].emit("error");
  assert.equal(e.live.healthy(), false);
});

test("activityPage → GET /activity,不是寫入", async () => {
  const { calls, writes } = make("b", { "/api/orgs/b/activity?before=9&limit=50": { items: [{ id: 8 }], next: 8 } });
  assert.deepEqual(await activityPage({ before: 9, limit: 50 }) as any, { items: [{ id: 8 }], next: 8 });
  assert.equal(writes(), 0);
  assert.ok(calls.includes("GET /api/orgs/b/activity?before=9&limit=50"));
});

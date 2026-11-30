// lib/format.ts 的輸出釘死(合併 fmt.ts / decisionModel 的時間格式時,以當時行為為準)。
import { test } from "node:test";
import assert from "node:assert/strict";
import { dateTime, dur, durationZh, hhmm, hm, monthDay, monthDayTime, num, pct, relative, relativeTimeZh } from "../src/lib/format.ts";

test("durationZh(中文)與 dur(英文縮寫)並存,輸出各自固定", () => {
  assert.equal(durationZh(0), "0 秒");
  assert.equal(durationZh(45), "45 秒");
  assert.equal(durationZh(59.6), "1 分 0 秒");
  assert.equal(durationZh(185), "3 分 5 秒");
  assert.equal(durationZh(3725), "1 小時 2 分");
  assert.equal(durationZh(null), "—");
  assert.equal(dur(45), "45s");
  assert.equal(dur(185), "3m 5s");
  assert.equal(dur(3725), "1h 2m");
  assert.equal(dur(NaN), "—");
  assert.equal(dur(null), "—");
});

test("pct 預設一位小數、num 縮寫", () => {
  assert.equal(pct(12.345), "12.3%");
  assert.equal(pct(12.345, 0), "12%");
  assert.equal(pct(12.345, 2), "12.35%");
  assert.equal(num(999.6), "1000");
  assert.equal(num(1500), "1.5k");
  assert.equal(num(2_500_000), "2.5M");
});

test("relative(Intl 短格式)", () => {
  const iso = (s: number) => new Date(Date.now() + s * 1000).toISOString();
  assert.equal(relative(null), "—");
  assert.equal(relative(iso(0)), "現在");
  assert.equal(relative(iso(-180)), "3 分鐘前");
  assert.equal(relative(iso(-7200)), "2 小時前");
  assert.equal(relative(iso(5000)), "1 小時後");
});

test("relativeTimeZh(手寫,有剛剛與年)", () => {
  const now = Date.parse("2026-01-10T00:00:00Z");
  assert.equal(relativeTimeZh("2026-01-09T23:59:30Z", now), "剛剛");
  assert.equal(relativeTimeZh("2026-01-10T01:00:00Z", now), "剛剛");
  assert.equal(relativeTimeZh("2025-01-09T00:00:00Z", now), "1 年前");
  assert.equal(relativeTimeZh("bad", now), "—");
  assert.equal(relativeTimeZh(null, now), "—");
});

test("日期時間格式", () => {
  const d = "2026-03-05T08:09:00";
  assert.ok(/^3\/5\s08:09$/.test(dateTime(d))); // 中間是 Intl 的特殊空白
  assert.equal(dateTime(null), "—");
  assert.equal(hm(d), "08:09");
  assert.equal(hm(null), "—");
  assert.equal(monthDay(d), "3月5日");
  assert.equal(monthDayTime(d), "3月5日 08:09");
  assert.equal(hhmm(d), "08:09");
});

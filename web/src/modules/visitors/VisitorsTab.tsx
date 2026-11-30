// 監控 › 網站訪客(plugin visitors 的分頁,見 modules/visitors/index.ts):網站的會員與訪客統計(後台「會員」頁同一份資料),
// 用組織設定的網站網址與管理員 token(組織憑證)讀取;唯讀。資料:view visitors(設定、憑證狀態)、action site_visitors(統計)、visitors_settings(改網址)。
import { Fragment, useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Bar, BarChart, Cell, LabelList, ResponsiveContainer, XAxis, YAxis } from "recharts";
import { action, useRun, useView } from "../../api";
import { Banner } from "../../components/Callout";
import { Card, cardClass } from "../../components/Card";
import { disclosureClass } from "../../components/Disclosure";
import { EmptyState } from "../../components/EmptyState";
import { Icon } from "../../components/Icon";
import { Pill } from "../../components/Pill";
import { Segmented } from "../../components/Segmented";
import { Spinner } from "../../components/Spinner";
import { hm, relative } from "../../lib/format";
import { OrgCredentialRow } from "../../sections/settings/OrgCredential";
import { Section } from "../../sections/settings/form";
import type { OrgCredential } from "../../server/credentials";
import css from "./visitors.module.css";

// MARK: 模型(Visitors/SiteVisitors.swift;缺欄位一律用預設值)
type SiteCount = { name: string; count: number };
type Lesson = {
  lesson: string; learners: number; completed: number; avgPercent: number; guestViews: number; guestVisitors: number; guestWatchedMs: number;
  guestBots: number; guestTracked: number; guestReady: number; guestFailed: number; guestPlayed: number; guestIdleVisibleMs: number; guestReadyAvgMs: number;
};
type Visit = { lesson: string; device: string; source: string; readyMs: number; loadError: string; visibleMs: number; events: { t: number; e: string }[]; openedAt?: string | null };
type PathCount = { steps: { lesson: string; played: boolean }[]; count: number; played: number };
type HomeStay = { guest: string; device: string; source: string; visits: number; totalMs: number; longestMs: number; maxScroll: number; lastOpened?: string | null };
type Login = { visits: number; outcomes: SiteCount[]; next: SiteCount[]; fails: SiteCount[]; googleReady: number; googleReadyAvgMs: number; googleFailed: number; googleErrors: SiteCount[] };
type Guest = { devices: SiteCount[]; sources: SiteCount[]; errors: SiteCount[]; idleVisible: SiteCount[]; idleVisits: Visit[]; homePaths: PathCount[]; homeVisits: number; homeStays: HomeStay[]; login: Login };
type Overview = { users: number; activeUsers: number; guests: number; lessons: Lesson[]; guestStats: Guest };

const n = (v: unknown) => (typeof v === "number" ? v : 0);
const s = (v: unknown) => (typeof v === "string" ? v : "");
const a = <T,>(v: unknown, f: (x: any) => T): T[] => (Array.isArray(v) ? v.map(f) : []);
const count = (x: any): SiteCount => ({ name: s(x?.name), count: n(x?.count) });
function decode(o: any): Overview {
  const g = o?.guestStats ?? {};
  const l = g.login ?? {};
  return {
    users: n(o?.users), activeUsers: n(o?.activeUsers), guests: n(o?.guests),
    lessons: a(o?.lessons, (x) => ({
      lesson: s(x?.lesson), learners: n(x?.learners), completed: n(x?.completed), avgPercent: n(x?.avgPercent), guestViews: n(x?.guestViews),
      guestVisitors: n(x?.guestVisitors), guestWatchedMs: n(x?.guestWatchedMs), guestBots: n(x?.guestBots), guestTracked: n(x?.guestTracked),
      guestReady: n(x?.guestReady), guestFailed: n(x?.guestFailed), guestPlayed: n(x?.guestPlayed), guestIdleVisibleMs: n(x?.guestIdleVisibleMs), guestReadyAvgMs: n(x?.guestReadyAvgMs),
    })),
    guestStats: {
      devices: a(g.devices, count), sources: a(g.sources, count), errors: a(g.errors, count), idleVisible: a(g.idleVisible, count),
      idleVisits: a(g.idleVisits, (x) => ({ lesson: s(x?.lesson), device: s(x?.device), source: s(x?.source), readyMs: n(x?.readyMs), loadError: s(x?.loadError), visibleMs: n(x?.visibleMs), events: a(x?.events, (e) => ({ t: n(e?.t), e: s(e?.e) })), openedAt: x?.openedAt ?? null })),
      homePaths: a(g.homePaths, (x) => ({ steps: a(x?.steps, (st) => ({ lesson: s(st?.lesson), played: !!st?.played })), count: n(x?.count), played: n(x?.played) })),
      homeVisits: n(g.homeVisits),
      homeStays: a(g.homeStays, (x) => ({ guest: s(x?.guest), device: s(x?.device), source: s(x?.source), visits: n(x?.visits), totalMs: n(x?.totalMs), longestMs: n(x?.longestMs), maxScroll: n(x?.maxScroll), lastOpened: x?.lastOpened ?? null })),
      login: { visits: n(l.visits), outcomes: a(l.outcomes, count), next: a(l.next, count), fails: a(l.fails, count), googleReady: n(l.googleReady), googleReadyAvgMs: n(l.googleReadyAvgMs), googleFailed: n(l.googleFailed), googleErrors: a(l.googleErrors, count) },
    },
  };
}

const RANGES = [
  { id: "all", label: "全部" }, { id: "30m", label: "30 分鐘" }, { id: "12h", label: "12 小時" }, { id: "1d", label: "1 天" }, { id: "7d", label: "7 天" },
] as const;
type RangeId = (typeof RANGES)[number]["id"];

const pct = (v: number, total: number) => (total > 0 ? `${((v / total) * 100).toFixed(0)}%` : "—");
function ms(v: number): string {
  const sec = v / 1000;
  if (sec < 60) return sec < 10 ? `${sec.toFixed(1)} 秒` : `${sec.toFixed(0)} 秒`;
  const m = Math.floor(sec / 60);
  return m < 60 ? `${m} 分 ${Math.floor(sec) % 60} 秒` : `${Math.floor(m / 60)} 小時 ${m % 60} 分`;
}
function label(name: string): string {
  return ({ "": "(直接進站)", under10s: "不到 10 秒", "10to60s": "10–60 秒", over60s: "超過 1 分鐘", bot: "爬蟲", mobile: "手機", tablet: "平板", desktop: "電腦" } as Record<string, string>)[name] ?? name;
}

/** view visitors(server.ts 的 visitorsView) */
type VisitorsView = { settings: { baseUrl: string; name: string }; credential: OrgCredential; canEdit: boolean; configured: boolean; error?: string | null };
/** action site_visitors:統計 + 資料的新舊(上游出錯或限流時是舊資料,附原因) */
type Snapshot = { fetchedAt?: string; stale?: boolean; rateLimited?: boolean; staleReason?: string };

export function VisitorsTab() {
  const [v, err] = useView<VisitorsView>("visitors");
  if (err && !v) return <EmptyState title="讀不到網站訪客設定" icon="person.3" message={err} />;
  if (!v) return <EmptyState title="讀取中…" icon="person.3" />;
  if (!v.configured) return <div className="page-scroll"><div className="page-inner"><div className={"col " + css.setup}><VisitorsSetup v={v} /></div></div></div>;
  return <VisitorsMain v={v} />;
}

/** 設定:網站網址與名稱(組織管理員改)、網站後台的管理員 token(組織憑證;要先有網址才能驗證) */
function VisitorsSetup({ v }: { v: VisitorsView }) {
  const [baseUrl, setBaseUrl] = useState(v.settings.baseUrl);
  const [name, setName] = useState(v.settings.name);
  const { busy, error, run } = useRun();
  const hasUrl = !!v.settings.baseUrl;
  return (
    <div className="col gap16">
      <div className="row gap8 h2"><Icon name="person.3" size={20} />網站訪客</div>
      <div className="muted">讀網站後台的會員與訪客統計(唯讀):用網站的網址與管理員 token,每分鐘最多向網站讀一次。</div>
      <Section header="1. 網站">
        {v.canEdit ? (
          <div className={"col gap12 " + css.pad12}>
            <div className={css.formGrid}>
              <span>網址</span><input className="input" placeholder="https://example.com" value={baseUrl} spellCheck={false} onChange={(e) => setBaseUrl(e.target.value)} />
              <span>名稱</span><input className="input" placeholder="顯示用的名稱(選填)" value={name} onChange={(e) => setName(e.target.value)} />
            </div>
            <span className="caption muted">只收 https。網站在內網時,請伺服器維運者把主機名稱加進 OMIXOR_VISITORS_ALLOWED_HOSTS。</span>
            {error && <Banner>{error}</Banner>}
            <div className="row gap8"><button className="btn" disabled={busy || !baseUrl.trim()} onClick={() => void run(() => action("visitors_settings", { baseUrl: baseUrl.trim(), name: name.trim() }))}>儲存</button></div>
          </div>
        ) : <div className={"muted " + css.pad12}>{hasUrl ? v.settings.baseUrl : "組織還沒設定網站網址,請洽組織管理員。"}</div>}
      </Section>
      <Section header="2. 管理員 token">
        {hasUrl ? <OrgCredentialRow cred={v.credential} canEdit={v.canEdit} note="組織還沒設定網站後台的管理員 token" /> : <div className={"muted " + css.pad12}>先設定網站網址,再貼上管理員 token。</div>}
      </Section>
      {v.error && <Banner>{v.error}</Banner>}
    </div>
  );
}

function VisitorsMain({ v }: { v: VisitorsView }) {
  const [range, setRange] = useState<RangeId>("1d");
  const [data, setData] = useState<Overview>();
  const [snap, setSnap] = useState<Snapshot>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();
  const [editing, setEditing] = useState(false);
  const busyRef = useRef(false);

  const load = useCallback(async (refresh = false) => {
    if (busyRef.current) return;
    busyRef.current = true;
    setLoading(true);
    try {
      const r = await action<any>("site_visitors", { range, refresh });
      setData(decode(r));
      setSnap({ fetchedAt: r?.fetchedAt, stale: !!r?.stale, rateLimited: !!r?.rateLimited, staleReason: r?.staleReason });
      setError(undefined);
    } catch (e: any) {
      setError(`讀取失敗:${e?.message ?? e}`);
    } finally {
      busyRef.current = false;
      setLoading(false);
    }
  }, [range]);

  // 換時間範圍、網址或憑證時重讀;開著這一頁時每 60 秒更新(核心 60 秒內共用同一份,不會多打網站)
  const scope = v.settings.baseUrl + "|" + v.credential.updatedAt;
  useEffect(() => { setData(undefined); void load(); }, [load, scope]);
  useEffect(() => {
    const t = window.setInterval(() => void load(), 60000);
    return () => window.clearInterval(t);
  }, [load]);

  const notice = snap?.rateLimited ? "網站限流,顯示的是快取的舊資料,稍後再重新整理" : snap?.stale ? `讀不到網站,顯示的是舊資料${snap.staleReason ? `(${snap.staleReason})` : ""}` : undefined;
  return (
    <div className="page-scroll">
      <div className="page-inner">
        <div className="row gap12 wrap">
          <Pill text={v.credential.account || v.settings.baseUrl} color="green" icon="person.crop.circle.badge.checkmark" />
          {v.settings.name && <span className="muted">{v.settings.name}</span>}
          {v.canEdit && <button className="btn link" onClick={() => setEditing(!editing)}>設定…</button>}
          <div className="grow" />
          <Segmented value={range} onChange={setRange} options={RANGES.map((r) => ({ value: r.id, label: r.label }))} />
          <button className="btn" title="重新整理" disabled={loading} onClick={() => void load(true)}>{loading ? <Spinner size={12} /> : <Icon name="arrow.clockwise" size={13} />}</button>
          {snap?.fetchedAt && <span className={"caption muted " + css.nowrap}>{hm(snap.fetchedAt)}</span>}
        </div>
        {editing && <Card><VisitorsSetup v={v} /></Card>}
        {notice && <Banner>{notice}</Banner>}
        {error && <Card><span className={"row gap6 " + css.orange + " " + css.selectable}><Icon name="exclamationmark.triangle.fill" size={13} />{error}</span></Card>}
        {data ? <Body d={data} range={range} /> : !loading && !error && <Card><EmptyState title="還沒有資料" icon="person.3" message="按「重新整理」讀取。" /></Card>}
      </div>
    </div>
  );
}

function Body({ d, range }: { d: Overview; range: RangeId }) {
  const player = d.lessons.filter((l) => !l.lesson.startsWith("gate:") && !l.lesson.startsWith("page:"));
  const gates = d.lessons.filter((l) => l.lesson.startsWith("gate:") && l.guestTracked > 0).map((l) => ({ name: l.lesson.slice(5), count: l.guestTracked })).sort((x, y) => y.count - x.count);
  const f = player.reduce((acc, l) => ({ tracked: acc.tracked + l.guestTracked, ready: acc.ready + l.guestReady, played: acc.played + l.guestPlayed, failed: acc.failed + l.guestFailed, bots: acc.bots + l.guestBots }), { tracked: 0, ready: 0, played: 0, failed: 0, bots: 0 });
  const g = d.guestStats;
  const steps = [
    { name: "打開", v: f.tracked, c: "var(--blue)" }, { name: "載入完成", v: f.ready, c: "var(--teal)" },
    { name: "有播放", v: f.played, c: "var(--green)" }, { name: "載入失敗", v: f.failed, c: "var(--red)" },
  ].map((x) => ({ ...x, label: `${x.v}  ${pct(x.v, f.tracked)}` }));
  const rows = player.filter((l) => l.guestTracked + l.learners + l.guestBots > 0).sort((x, y) => y.guestTracked - x.guestTracked || y.learners - x.learners);

  return (
    <>
      <div className={"grid " + css.kpiGrid}>
        <Kpi title={range === "all" ? "會員" : "新會員"} value={d.users} sub={`有進度 ${d.activeUsers}`} />
        <Kpi title="訪客" value={d.guests} sub="不同的訪客代號" />
        <Kpi title="課程頁打開" value={f.tracked} sub={`真人;爬蟲另有 ${f.bots}`} />
        <Kpi title="有播放" value={pct(f.played, f.tracked)} sub={`${f.played} 次`} />
        <Kpi title="首頁造訪" value={g.homeVisits} sub={`登入頁 ${g.login.visits} 次`} />
      </div>
      <Card title="訪客漏斗" subtitle="未登入的真人打開課程頁 → 播放器載入完成 → 有播放(有播放器的課加總;不含爬蟲與登入門檻)">
        <div className={css.funnel}>
          <ResponsiveContainer width="100%" height="100%">
            <BarChart data={steps} layout="vertical" margin={{ left: 0, right: 90, top: 0, bottom: 0 }}>
              <XAxis type="number" hide />
              <YAxis type="category" dataKey="name" width={64} tick={{ fontSize: 11, fill: "var(--fg2)" }} axisLine={false} tickLine={false} />
              <Bar dataKey="v" isAnimationActive={false} barSize={18}>
                {steps.map((x) => <Cell key={x.name} fill={x.c} />)}
                <LabelList dataKey="label" position="right" style={{ fontSize: "var(--fs-xs)", fill: "var(--fg2)" }} />
              </Bar>
            </BarChart>
          </ResponsiveContainer>
        </div>
      </Card>
      <Card title="各課概況" subtitle="訪客的漏斗與會員的進度;只列有紀錄的課">
        {rows.length === 0 ? <span className="muted">這段時間沒有紀錄</span> : (
          <div className="hscroll"><div className={"num " + css.gridTable + " " + css.lessonTable}>
            {["課", "訪客", "打開", "載入", "播放", "失敗", "平均載入", "訪客播放", "會員", "看完", "平均進度"].map((h, i) => (
              <span key={h} className={css.h + (i === 0 ? " " + css.jStart : "")}>{h}</span>
            ))}
            <span className={css.sep} />
            {rows.map((l) => (
              <Fragment key={l.lesson}>
                <span className={"mono " + css.jStart}>{l.lesson}</span>
                <span>{l.guestVisitors}</span>
                <span>{l.guestTracked}</span>
                <span>{pct(l.guestReady, l.guestTracked)}</span>
                <span className={l.guestTracked > 0 && l.guestPlayed * 2 < l.guestTracked ? css.orange : undefined}>{pct(l.guestPlayed, l.guestTracked)}</span>
                <span className={l.guestFailed > 0 ? "c-red" : css.fg2}>{l.guestFailed > 0 ? l.guestFailed : "—"}</span>
                <span>{l.guestReadyAvgMs > 0 ? ms(l.guestReadyAvgMs) : "—"}</span>
                <span>{l.guestWatchedMs > 0 ? ms(l.guestWatchedMs) : "—"}</span>
                <span>{l.learners}</span>
                <span>{l.completed}</span>
                <span>{l.learners > 0 ? `${l.avgPercent.toFixed(0)}%` : "—"}</span>
              </Fragment>
            ))}
          </div></div>
        )}
      </Card>
      <div className={"grid " + css.countGrid}>
        <CountCard title="裝置" subtitle="每種裝置打開幾次(含爬蟲)" items={g.devices} />
        <CountCard title="進站來源" subtitle="真人從哪裡進來" items={g.sources} />
        <CountCard title="沒播放的停留" subtitle="打開後沒播放,頁面在前景多久" items={g.idleVisible} />
        <CountCard title="載入錯誤" subtitle="真人遇到的播放器錯誤" items={g.errors} />
        <CountCard title="登入門檻" subtitle="訪客打開要登入的課" items={gates} />
      </div>
      <Card title="從首頁進來的路徑" subtitle="第一站是首頁的造訪(相隔 30 分鐘以上算另一次),最常見的在前;▶ 表示那一站有播放">
        {g.homePaths.length === 0 ? <span className="caption muted">沒有資料</span> : (
          <div className="col gap6">
            {g.homePaths.map((p, i) => (
              <div key={i} className={"row gap8 " + css.baseline}>
                <span className={"num " + css.pathCount}>{p.count} 次</span>
                <span className={"mono grow " + css.selectable}>{p.steps.map((st) => (st.played ? "▶ " : "") + st.lesson).join("  →  ")}</span>
                {p.played > 0 && <Pill text={`有播放 ${p.played}`} color="green" />}
              </div>
            ))}
          </div>
        )}
      </Card>
      <Card title="首頁停留" subtitle="每個真人訪客在首頁停留多久(頁面在前景的時間),最近來過的在前">
        {g.homeStays.length === 0 ? <span className="caption muted">沒有資料</span> : (
          <>
            <div className="hscroll"><div className={"num " + css.gridTable + " " + css.stayTable}>
              {["最後造訪", "訪客", "裝置", "來源", "次數", "合計", "最長", "捲動"].map((h) => <span key={h} className={css.h}>{h}</span>)}
              <span className={css.sep} />
              {g.homeStays.slice(0, 20).map((h, i) => (
                <Fragment key={i}>
                  <span>{h.lastOpened ? relative(h.lastOpened) : "—"}</span>
                  <span className="mono">{h.guest}</span>
                  <span>{h.device}</span>
                  <span className="ellipsis">{h.source || "直接"}</span>
                  <span className={css.jEnd}>{h.visits}</span>
                  <span className={css.jEnd}>{ms(h.totalMs)}</span>
                  <span className={css.jEnd}>{ms(h.longestMs)}</span>
                  <span className={css.jEnd}>{h.maxScroll}%</span>
                </Fragment>
              ))}
            </div></div>
            {g.homeStays.length > 20 && <span className="caption muted">還有 {g.homeStays.length - 20} 人</span>}
          </>
        )}
      </Card>
      <Card title="登入／註冊頁" subtitle={`訪客打開登入頁 ${g.login.visits} 次;Google 按鈕載入 ${g.login.googleReady} 次(平均 ${g.login.googleReadyAvgMs > 0 ? ms(g.login.googleReadyAvgMs) : "—"}),失敗 ${g.login.googleFailed} 次`}>
        <div className={"grid g4 " + css.alignStart}>
          <MiniList title="結果" items={g.login.outcomes} />
          <MiniList title="登入後要去" items={g.login.next} />
          <MiniList title="失敗訊息" items={g.login.fails} />
          <MiniList title="Google 按鈕錯誤" items={g.login.googleErrors} />
        </div>
      </Card>
      <Card title="最近沒播放的造訪" subtitle="打開了卻沒有播放的真人造訪(含登入門檻),新的在前;展開看足跡">
        {g.idleVisits.length === 0 ? <span className="caption muted">沒有資料</span> : (
          <div className="col gap4">
            {g.idleVisits.map((v, i) => (
              <details key={i} className={disclosureClass.chevron}>
                <summary className="wrap">
                  <span className={"caption muted " + css.w70}>{v.openedAt ? relative(v.openedAt) : "—"}</span>
                  <span className="mono">{v.lesson}</span>
                  <span className="caption muted">{v.device} · {v.source || "直接"}</span>
                  <span className="caption muted">前景 {ms(v.visibleMs)}</span>
                  {v.loadError ? <Pill text={v.loadError} color="red" /> : v.readyMs > 0 ? <span className="caption muted">載入 {ms(v.readyMs)}</span> : null}
                </summary>
                <div className={"col " + css.steps}>
                  {v.events.length === 0 ? <span className="caption muted">沒有足跡</span> : v.events.map((e, j) => (
                    <span key={j} className="row gap8 mono caption">
                      <span className={"muted " + css.w70 + " " + css.right}>{ms(e.t)}</span>
                      <span className={css.selectable}>{e.e}</span>
                    </span>
                  ))}
                </div>
              </details>
            ))}
          </div>
        )}
      </Card>
    </>
  );
}

function Kpi({ title, value, sub }: { title: string; value: ReactNode; sub: string }) {
  return (
    <div className={cardClass + " " + css.kpi}>
      <span className="caption muted">{title}</span>
      <span className={"num ellipsis " + css.kpiValue}>{value}</span>
      <span className="caption muted ellipsis">{sub}</span>
    </div>
  );
}

function CountCard({ title, subtitle, items }: { title: string; subtitle: string; items: SiteCount[] }) {
  const max = Math.max(1, ...items.map((c) => c.count));
  return (
    <Card title={title} subtitle={subtitle}>
      {items.length === 0 ? <span className="caption muted">沒有資料</span> : (
        <div className="col gap6">
          {items.map((c, i) => (
            <div key={i} className={"col " + css.gap2}>
              <div className="row caption"><span className="ellipsis grow">{label(c.name)}</span><span className="muted num">{c.count}</span></div>
              <div className={css.bar} style={{ width: `${(c.count / max) * 100}%` }} />
            </div>
          ))}
        </div>
      )}
    </Card>
  );
}

function MiniList({ title, items }: { title: string; items: SiteCount[] }) {
  return (
    <div className="col gap4">
      <span className={"caption muted " + css.bold}>{title}</span>
      {items.length === 0 && <span className="caption muted">—</span>}
      {items.map((c, i) => (
        <div key={i} className="row caption"><span className={"ellipsis grow " + css.selectable}>{c.name}</span><span className="muted num">{c.count}</span></div>
      ))}
    </div>
  );
}

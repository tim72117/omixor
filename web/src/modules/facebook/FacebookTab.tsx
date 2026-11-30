// AI 自動化 › 粉絲專頁(plugin facebook 的分頁,見 modules/facebook/index.ts):Facebook 粉絲專頁的貼文與成效、排程貼文、貼文草稿。
// 資料:view facebook(設定、憑證狀態、我是不是組織管理員);動作 fb_pages / fb_posts / fb_insights / fb_scheduled / fb_drafts(讀)、
// fb_draft_save / fb_draft_delete(任何成員)、fb_draft_publish / fb_draft_resolve / fb_scheduled_cancel(只有組織管理員,而且一定先跳確認框、送 confirm: true)、facebook_settings。
// 憑證是組織共用的各專頁 Page access token(JSON),走通用的憑證卡片,或用「使用 Meta 登入」取得(MetaLogin.tsx);只有組織管理員能在這個網頁發佈、排程與取消排程(API token 不行),AI(MCP)只能存草稿。
import { useCallback, useEffect, useRef, useState } from "react";
import { action, useRun, useView } from "../../api";
import { Banner } from "../../components/Callout";
import { Card } from "../../components/Card";
import { useConfirm } from "../../components/Confirm";
import { EmptyState } from "../../components/EmptyState";
import { Icon } from "../../components/Icon";
import { Pill } from "../../components/Pill";
import { Segmented } from "../../components/Segmented";
import { Spinner } from "../../components/Spinner";
import { useRouteParam } from "../../lib/nav";
import { dateTime, hm, relative } from "../../lib/format";
import { OrgCredentialRow } from "../../sections/settings/OrgCredential";
import { Section } from "../../sections/settings/form";
import { DraftsPanel } from "./DraftsPanel";
import { MetaLogin } from "./MetaLogin";
import {
  CONNECT_PARAM, freshNotice, metricLabel, metricStatusLabel, metricValue,
  type FacebookView, type InsightsRes, type Metric, type PagesRes, type PostsRes,
} from "./model";
import css from "./facebook.module.css";

/** 讀一個 action(換參數就重讀);reload(true) = 手動重新整理(後端節流) */
function useFb<T>(name: string, args: Record<string, unknown>, enabled = true) {
  const key = JSON.stringify([name, args]);
  const [data, setData] = useState<T>();
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(false);
  const seq = useRef(0);
  const load = useCallback(async (refresh = false) => {
    const n = ++seq.current;
    setLoading(true);
    try {
      const r = await action<T>(name, { ...JSON.parse(key)[1], refresh });
      if (n === seq.current) { setData(r); setError(undefined); }
    } catch (e: any) {
      if (n === seq.current) setError(String(e?.message ?? e));
    } finally {
      if (n === seq.current) setLoading(false);
    }
  }, [key, name]);
  useEffect(() => { if (!enabled) return; setData(undefined); void load(); }, [load, enabled]);
  return { data, error, loading, reload: load };
}

export function FacebookTab() {
  const [v, err] = useView<FacebookView>("facebook");
  if (err && !v) return <EmptyState title="讀不到粉絲專頁設定" icon="hand.thumbsup" message={err} />;
  if (!v) return <EmptyState title="讀取中…" icon="hand.thumbsup" />;
  if (!v.configured) return <div className="page-scroll"><div className="page-inner"><div className={"col " + css.wrap}><Setup v={v} /></div></div></div>;
  return <Main v={v} />;
}

/** 設定:各專頁的 Page access token(組織憑證,JSON;存之前會逐一向 Facebook 驗證)與 Graph API 版本 */
function Setup({ v }: { v: FacebookView }) {
  const [version, setVersion] = useState(v.settings.apiVersion);
  const [ids, setIds] = useState(v.settings.pages.map((p) => p.id).join(", "));
  const { busy, error, run } = useRun();
  const save = () => run(() => {
    const names = new Map(v.settings.pages.map((p) => [p.id, p.name]));
    const pages = ids.split(/[\s,]+/).filter(Boolean).map((id) => ({ id, name: names.get(id) ?? "" }));
    return action("facebook_settings", { apiVersion: version.trim(), pages });
  });
  return (
    <div className="col gap16">
      <div className="row gap8 h2"><Icon name="hand.thumbsup" size={20} />粉絲專頁</div>
      <div className={"muted " + css.hint}>
        讀取粉絲專頁的貼文、成效與排程貼文,管理貼文草稿。發佈與排程只能由組織管理員在這個網頁上按(API token 不行);AI(MCP)只能存草稿。
      </div>
      <Section header="1. 專頁權杖">
        <div className={"col gap8 " + css.pad12}>
          <span className="caption muted">
            貼上 JSON:<span className={css.code}>{'{"pages":[{"id":"專頁 id","token":"Page access token"}]}'}</span>(最多 50 個專頁),或用下面的「使用 Meta 登入」取得。
            Page access token 要有 pages_show_list、pages_read_engagement、pages_manage_posts、read_insights 權限,用長期權杖換出來的不會過期。
          </span>
        </div>
        <OrgCredentialRow cred={v.credential} canEdit={v.canEdit} note="組織還沒設定粉絲專頁的權杖" />
      </Section>
      {v.canEdit && <MetaLogin v={v} />}
      {v.canEdit && (
        <Section header="2. 進階(選填)">
          <div className={"col gap8 " + css.pad12}>
            <label className="row gap8"><span>Graph API 版本</span><input className="input" placeholder="預設 v24.0" value={version} spellCheck={false} onChange={(e) => setVersion(e.target.value)} /></label>
            <label className="row gap8"><span>只管理這些專頁</span><input className="input" placeholder="專頁 id,用逗號分隔;空白 = 權杖裡的全部" value={ids} spellCheck={false} onChange={(e) => setIds(e.target.value)} /></label>
            {error && <Banner>{error}</Banner>}
            <div className="row gap8"><button className="btn" disabled={busy} onClick={() => void save()}>儲存</button></div>
          </div>
        </Section>
      )}
      {v.error && <Banner>{v.error}</Banner>}
    </div>
  );
}

type SubTab = "posts" | "scheduled" | "drafts";
const SUB_TABS: { value: SubTab; label: string }[] = [{ value: "drafts", label: "草稿" }, { value: "posts", label: "貼文" }, { value: "scheduled", label: "排程" }];

function Main({ v }: { v: FacebookView }) {
  const pages = useFb<PagesRes>("fb_pages", {});
  const [pageId, setPageId] = useState("");
  const [tab, setTab] = useState<SubTab>("drafts");
  // 從 Meta 登入回來、或有等著完成的登入:直接打開設定
  const [returned] = useRouteParam(CONNECT_PARAM);
  const [editing, setEditing] = useState(!!returned || !!v.login?.pending);
  // 換了權杖、版本或管理的專頁:專頁清單重讀(第一次由 useFb 自己讀)
  const source = JSON.stringify([v.credential.updatedAt, v.credential.checkedAt, v.settings]);
  const loaded = useRef(source);
  const { reload } = pages;
  useEffect(() => { if (loaded.current !== source) { loaded.current = source; void reload(); } }, [source, reload]);
  const list = pages.data?.pages ?? [];
  const current = list.find((p) => p.id === pageId) ?? list[0];
  useEffect(() => { if (!pageId && list[0]) setPageId(list[0].id); }, [pageId, list]);
  const notice = freshNotice(pages.data);

  return (
    <div className="page-scroll">
      <div className="page-inner">
        <div className="row gap12 wrap">
          <Pill text={v.credential.account || "已連線"} color="green" icon="person.crop.circle.badge.checkmark" />
          {v.credential.checkedAt && <span className="caption muted">上次驗證 {relative(v.credential.checkedAt)}</span>}
          {v.canEdit && <button className="btn link" onClick={() => setEditing(!editing)}>設定…</button>}
          <div className="grow" />
          {list.length > 0 && (
            <select className="select" value={current?.id ?? ""} onChange={(e) => setPageId(e.target.value)} aria-label="專頁">
              {list.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select>
          )}
          <button className="btn" title="重新整理" disabled={pages.loading} onClick={() => void pages.reload(true)}>{pages.loading ? <Spinner size={12} /> : <Icon name="arrow.clockwise" size={13} />}</button>
          {pages.data?.fetchedAt && <span className={"caption muted " + css.nowrap}>{hm(pages.data.fetchedAt)}</span>}
        </div>
        {editing && <Card><Setup v={v} /></Card>}
        {notice && <Banner>{notice}</Banner>}
        {pages.error && <Banner>{pages.error}</Banner>}
        {current?.error && <Banner>{`${current.name}:${current.error}`}</Banner>}
        <Segmented value={tab} onChange={setTab} options={SUB_TABS} />
        {!current ? (pages.loading ? <EmptyState title="讀取中…" icon="hand.thumbsup" /> : null) : (
          tab === "posts" ? <PostsPanel pageId={current.id} />
            : tab === "scheduled" ? <ScheduledPanel pageId={current.id} pageName={current.name} canPublish={v.canPublish} />
            : <DraftsPanel pageId={current.id} pages={list.map((p) => ({ id: p.id, name: p.name }))} canPublish={v.canPublish} orgId={v.orgId} />
        )}
      </div>
    </div>
  );
}

// MARK: 貼文與成效

function Kpi({ m }: { m: Metric }) {
  const status = metricStatusLabel(m);
  return (
    <div className="card col kpi" title={m.note ?? undefined}>
      <span className="caption muted">{metricLabel(m)}</span>
      <span className={css.kpiValue}>{metricValue(m)}</span>
      {status && <span className="caption muted">{status}</span>}
    </div>
  );
}

function PostsPanel({ pageId }: { pageId: string }) {
  const ins = useFb<InsightsRes>("fb_insights", { page: pageId, period: "day", days: 28 });
  const posts = useFb<PostsRes>("fb_posts", { page: pageId, limit: 20 });
  const pi = ins.data?.pages[0];
  const pp = posts.data?.pages[0];
  const notice = freshNotice(pp) ?? freshNotice(pi);
  return (
    <div className="col gap12">
      <Card title="近 28 天成效" subtitle="每日加總;追蹤數是最新的值。Meta 淘汰或取不到的指標顯示「—」" right={ins.loading ? <Spinner size={12} /> : undefined}>
        {ins.error ? <Banner>{ins.error}</Banner> : pi?.error ? <Banner>{pi.error}</Banner> : pi ? (
          <div className={"grid " + css.kpiGrid}>{pi.metrics.map((m) => <Kpi key={m.key} m={m} />)}</div>
        ) : <span className="muted">讀取中…</span>}
      </Card>
      {notice && <Banner>{notice}</Banner>}
      <Card title="最近貼文" right={posts.loading ? <Spinner size={12} /> : undefined}>
        {posts.error ? <Banner>{posts.error}</Banner> : !pp ? <span className="muted">讀取中…</span> : pp.posts.length === 0 ? <span className="muted">還沒有貼文</span> : (
          <div className="col gap12">
            {pp.posts.map((p) => (
              <div key={p.id} className={"row gap12 " + css.postRow}>
                {p.picture && <img className={css.thumb} src={p.picture} alt="" referrerPolicy="no-referrer" />}
                <div className="col gap4 grow">
                  <span className={css.pre + " " + css.selectable}>{p.message || "(沒有文字)"}</span>
                  <div className="row gap8 wrap caption muted">
                    <span>{dateTime(p.createdTime)}</span>
                    {p.reactions != null && <span>心情 {p.reactions}</span>}
                    {p.comments != null && <span>留言 {p.comments}</span>}
                    {p.shares != null && <span>分享 {p.shares}</span>}
                    {p.insights.filter((m) => m.status === "ok" && m.key !== "reactions").map((m) => <span key={m.key}>{metricLabel(m)} {metricValue(m)}</span>)}
                    {p.permalink && <a href={p.permalink} target="_blank" rel="noopener noreferrer">在 Facebook 開啟</a>}
                  </div>
                </div>
              </div>
            ))}
          </div>
        )}
      </Card>
    </div>
  );
}

// MARK: 排程貼文

function ScheduledPanel({ pageId, pageName, canPublish }: { pageId: string; pageName: string; canPublish: boolean }) {
  const q = useFb<PostsRes>("fb_scheduled", { page: pageId });
  const [dlg, ask] = useConfirm();
  const { busy, error, run } = useRun();
  const pp = q.data?.pages[0];
  const cancel = (id: string, text: string) => ask({
    title: "取消這則排程貼文?",
    message: `「${text.slice(0, 60) || "(沒有文字)"}」會從 Facebook 刪除,不會發佈。對應的草稿會回到「草稿」狀態。`,
    buttons: [{ label: "取消排程", danger: true, onClick: () => void run(async () => { await action("fb_scheduled_cancel", { id, page: pageId, confirm: true }); await q.reload(); }) }],
  });
  return (
    <Card title={`${pageName} 的排程貼文`} subtitle="Facebook 在排定的時間自行發佈" right={q.loading ? <Spinner size={12} /> : undefined}>
      {freshNotice(pp) && <Banner>{freshNotice(pp)}</Banner>}
      {error && <Banner>{error}</Banner>}
      {q.error ? <Banner>{q.error}</Banner> : !pp ? <span className="muted">讀取中…</span> : pp.scheduled.length === 0 ? <span className="muted">沒有排程中的貼文</span> : (
        <div className="col gap12">
          {pp.scheduled.map((p) => (
            <div key={p.id} className={"row gap12 " + css.postRow}>
              <div className="col gap4 grow">
                <span className={css.pre + " " + css.selectable}>{p.message || "(沒有文字)"}</span>
                <span className="caption muted">排程 {dateTime(p.scheduledTime)}</span>
              </div>
              {canPublish && <button className="btn danger" disabled={busy} onClick={() => cancel(p.id, p.message)}>取消排程</button>}
            </div>
          ))}
        </div>
      )}
      {!canPublish && <div className="caption muted">只有組織管理員能取消排程。</div>}
      {dlg}
    </Card>
  );
}

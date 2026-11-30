// CI/CD › 旁白發佈(plugin voice 的分頁,見 modules/voice/index.ts):送出旁白工作、本機代理(omixor-voice-agent)產生、
// 在這裡看 diff 與試聽、按下發佈寫進網站(線上立即生效,不用重新部署;寫完會讀回比對)。
// 資料:view voice(設定、憑證狀態)、voice_jobs(清單)、action voice_job(詳情)、voice_submit / voice_cancel / voice_retry / voice_discard / voice_publish / voice_settings。
// 發佈只有這個畫面的人能做(核心要求網頁登入的組織管理員 + 確認),MCP 與代理都不能。
import { useEffect, useState } from "react";
import { action, useActionQuery, useRun, useView } from "../../api";
import { Banner } from "../../components/Callout";
import { Card, cardTitleClass } from "../../components/Card";
import { Check } from "../../components/Check";
import { useConfirm } from "../../components/Confirm";
import { disclosureClass } from "../../components/Disclosure";
import { EmptyState } from "../../components/EmptyState";
import { Icon } from "../../components/Icon";
import { Pill } from "../../components/Pill";
import { SIcon } from "../../components/SIcon";
import { useAct } from "../../components/Toast";
import { hhmm, relative } from "../../lib/format";
import { OrgCredentialRow } from "../../sections/settings/OrgCredential";
import { Section } from "../../sections/settings/form";
import type { OrgCredential } from "../../server/credentials";
import { canCancel, canDiscard, canPublish, canRetry, diffLines, isActive, jobTitle, playableAudio, publishMessage, shortPath, STATE, type Job, type JobDetail } from "./model";
import css from "./voice.module.css";

/** view voice(server.ts 的 voiceView) */
type VoiceView = { settings: { baseUrl: string; bucket: string; isProduction: boolean }; credential: OrgCredential; canEdit: boolean; configured: boolean; error?: string | null };

const hostOf = (u: string) => { try { return new URL(u).host; } catch { return u; } };

export function VoiceTab() {
  const [v, err] = useView<VoiceView>("voice");
  if (err && !v) return <EmptyState title="讀不到旁白發佈設定" icon="waveform" message={err} />;
  if (!v) return <EmptyState title="讀取中…" icon="waveform" />;
  if (!v.configured) return <div className="page-scroll"><div className="page-inner"><div className={"col " + css.setup}><VoiceSetup v={v} /></div></div></div>;
  return <VoiceMain v={v} />;
}

/** 設定:網站網址(發佈目的地)、試聽的 bucket、是不是正式站(組織管理員改);網站後台的管理員 token(組織憑證;要先有網址才能驗證) */
function VoiceSetup({ v }: { v: VoiceView }) {
  const [baseUrl, setBaseUrl] = useState(v.settings.baseUrl);
  const [bucket, setBucket] = useState(v.settings.bucket);
  const [prod, setProd] = useState(v.settings.isProduction);
  const { busy, error, run } = useRun();
  const hasUrl = !!v.settings.baseUrl;
  return (
    <div className="col gap16">
      <div className="row gap8 h2"><Icon name="waveform" size={20} />旁白發佈</div>
      <div className="muted">旁白由你本機的代理程式(omixor-voice-agent)產生;產生完在這裡審核、試聽,按下發佈才會寫進網站。</div>
      <Section header="1. 發佈目的地">
        {v.canEdit ? (
          <div className={"col gap12 " + css.pad12}>
            <div className={css.formGrid}>
              <span>網站網址</span><input className="input" placeholder="https://example.com" value={baseUrl} spellCheck={false} onChange={(e) => setBaseUrl(e.target.value)} />
              <span>GCS bucket</span><input className="input mono" placeholder="試聽用的 bucket 名稱(選填)" value={bucket} spellCheck={false} onChange={(e) => setBucket(e.target.value)} />
              <span>正式站</span>
              <label className="row gap6"><input type="checkbox" checked={prod} onChange={(e) => setProd(e.target.checked)} />發佈時用較強的警語</label>
            </div>
            <span className="caption muted">只收 https。網站在內網時,請伺服器維運者把主機名稱加進 OMIXOR_VOICE_ALLOWED_HOSTS。</span>
            {error && <Banner>{error}</Banner>}
            <div className="row gap8"><button className="btn" disabled={busy || !baseUrl.trim()} onClick={() => void run(() => action("voice_settings", { baseUrl: baseUrl.trim(), bucket: bucket.trim(), isProduction: prod }))}>儲存</button></div>
          </div>
        ) : <div className={"muted " + css.pad12}>{hasUrl ? v.settings.baseUrl : "組織還沒設定旁白發佈的網站網址,請洽組織管理員。"}</div>}
      </Section>
      <Section header="2. 網站管理員 token(只用來發佈)">
        {hasUrl ? <OrgCredentialRow cred={v.credential} canEdit={v.canEdit} note="組織還沒設定網站後台的管理員 token" /> : <div className={"muted " + css.pad12}>先設定網站網址,再貼上管理員 token。</div>}
      </Section>
      {v.error && <Banner>{v.error}</Banner>}
    </div>
  );
}

function VoiceMain({ v }: { v: VoiceView }) {
  const [jobs, err, reload] = useView<Job[]>("voice_jobs");
  const list = Array.isArray(jobs) ? jobs : [];
  const [editing, setEditing] = useState(false);
  // 有排隊中或執行中的工作時,每 15 秒重讀一次(代理在本機做完會回報給伺服器)
  const active = list.some((j) => isActive(j.state));
  useEffect(() => {
    if (!active) return;
    const t = window.setInterval(reload, 15000);
    return () => window.clearInterval(t);
  }, [active, reload]);
  return (
    <div className="page-scroll">
      <div className="page-inner">
        <Card title="發佈目的地" subtitle="發佈 = 把 .voice.json 寫進這個網站(PUT /api/admin/scripts),線上立即生效,不用重新部署;寫完會用 API 讀回比對"
          right={v.canEdit ? <button className="btn" onClick={() => setEditing(!editing)}>{editing ? "關閉" : "設定…"}</button> : undefined}>
          <div className="row gap12 wrap">
            <Pill text={hostOf(v.settings.baseUrl)} color={v.settings.isProduction ? "red" : "green"} icon="globe" />
            {v.settings.isProduction && <span className="caption muted">正式站</span>}
            <span className="caption muted">{v.credential.account ? `管理員 token:${v.credential.account}` : "管理員 token 已設定"}</span>
            {!v.settings.bucket && <span className="caption muted">(沒填 bucket 也能試聽:音檔網址由代理回報)</span>}
          </div>
          {editing && <div className={"col " + css.pad12}><VoiceSetup v={v} /></div>}
        </Card>
        {v.canEdit && <NewJobCard />}
        {err && list.length === 0 ? (
          <Card><div className={css.emptyBox}><EmptyState title="讀不到旁白工作" icon="waveform" message={err} /></div></Card>
        ) : list.length === 0 ? (
          <Card><div className={css.emptyBox}><EmptyState title="還沒有旁白工作" icon="waveform" message="在上面送出工作,或讓 AI 透過 MCP 的 voice_submit 分派;本機要開著 omixor-voice-agent 才會有人領。" /></div></Card>
        ) : list.map((j) => <JobCard key={j.id} job={j} v={v} reload={reload} />)}
      </div>
    </div>
  );
}

/** 送出工作:腳本路徑(.voice.json)與每份前幾段;collect 是收之前送出的批次 */
function NewJobCard() {
  const [kind, setKind] = useState<"batch" | "collect">("batch");
  const [script, setScript] = useState("web/src/content/live/");
  const [limit, setLimit] = useState(0);
  const [all, setAll] = useState(false);
  const { busy, error, run } = useRun();
  // 收結果與「全部腳本」的批次不需要指定腳本
  const noScript = kind === "collect" || all;
  const options = { ...(kind === "batch" && all ? { all: true } : {}), ...(limit > 0 ? { limit } : {}) };
  const submit = () => run(async () => {
    await action("voice_submit", { kind, script: noScript ? "" : script.trim(), options });
  });
  return (
    <Card title="送出旁白工作" subtitle="本機代理領到後執行 npm run voice(batch = 缺的旁白整包送到 Gemini Batch API,約一半價格;collect = 收結果)。一次只跑一個,其餘排隊(最多 50 個)">
      <div className="row gap12 wrap">
        <select className="select" value={kind} onChange={(e) => setKind(e.target.value as "batch" | "collect")}>
          <option value="batch">送出批次(batch)</option>
          <option value="collect">收結果(collect)</option>
        </select>
        <input className="input mono grow" disabled={noScript} spellCheck={false} placeholder="web/src/content/live/launch/2.1.voice.json" value={script} onChange={(e) => setScript(e.target.value)} />
        {kind === "batch" && <Check on={all} onChange={setAll}>全部腳本</Check>}
        <span className="row gap6">
          <span>{limit === 0 ? "不限段數" : `每份前 ${limit} 段`}</span>
          <button className="btn small" disabled={limit <= 0} onClick={() => setLimit(limit - 1)}>−</button>
          <button className="btn small" disabled={limit >= 200} onClick={() => setLimit(limit + 1)}>+</button>
        </span>
      </div>
      <div className="row gap8">
        {error && <span className={"caption row gap4 " + css.err}><SIcon name="exclamationmark.triangle.fill" size={12} />{error}</span>}
        <span className="grow" />
        <button className="btn primary" disabled={busy || (!noScript && !script.trim())} onClick={() => void submit()}>送出工作</button>
      </div>
    </Card>
  );
}

function JobCard({ job, v, reload }: { job: Job; v: VoiceView; reload: () => void }) {
  const [open, setOpen] = useState(job.state === "review");
  const [dlg, ask] = useConfirm();
  const { run, toastEl } = useAct();
  const st = STATE[job.state] ?? { label: job.state, icon: "circle", color: "gray" };
  const host = hostOf(v.settings.baseUrl);
  const after = reload;
  const act = (name: "voice_cancel" | "voice_retry" | "voice_discard") => run(async () => { await action(name, { id: job.id }); after(); });
  return (
    <Card>
      <div className={css.baseline + " gap8"}>
        <span className={css.jobId} title={job.id}>{job.id.slice(0, 8)}</span>
        <span className={cardTitleClass + " ellipsis"}>{jobTitle(job)}</span>
        <Pill text={st.label} color={st.color} icon={st.icon} />
        <span className="grow" />
        <span className={"caption muted " + css.noShrink}>{job.requestedBy ?? ""} · {relative(job.createdAt)}</span>
      </div>
      <div className={"row wrap caption " + css.gap16}>
        {job.agent && <span className="row gap4"><span className="muted">代理</span><span className={css.selectable}>{job.agent}</span></span>}
        {job.state === "running" && job.leaseUntil && <span className="row gap4"><span className="muted">租約到</span><span className="num">{hhmm(job.leaseUntil)}</span></span>}
        {job.publishedAt && <span className="row gap4"><span className="muted">發佈於</span><span>{relative(job.publishedAt)}{job.publishedBy ? ` · ${job.publishedBy}` : ""}</span></span>}
        {job.files.length > 0 && <span className="row gap4"><span className="muted">檔案</span><span className="num">{job.files.length}</span></span>}
        {job.audioCount > 0 && <span className="row gap4"><span className="muted">新音檔</span><span className="num">{job.audioCount}</span></span>}
      </div>
      {job.message && <div className={"caption " + (job.state === "failed" ? "c-warn " : "muted ") + css.selectable}>{job.message}</div>}
      {(job.files.length > 0 || job.audioCount > 0 || job.state === "failed") && (
        <details className={disclosureClass.native} open={open} onToggle={(e) => setOpen((e.currentTarget as HTMLDetailsElement).open)}>
          <summary>變動的內容(diff、試聽、代理的紀錄)</summary>
          {open && <JobDetailView id={job.id} rev={job.updatedAt} />}
        </details>
      )}
      <div className="row gap8">
        {canCancel(job.state) && v.canEdit && <button className="btn" onClick={() => act("voice_cancel")}>取消</button>}
        {canRetry(job) && v.canEdit && <button className="btn" onClick={() => act("voice_retry")}>重試</button>}
        {canDiscard(job.state) && v.canEdit && <button className="btn" onClick={() => ask({
          title: "從清單移除這筆工作?",
          message: "只移除這裡的紀錄(diff、試聽清單、代理的紀錄),網站上已經發佈的內容不受影響。移除後無法復原。",
          buttons: [{ label: "移除", danger: true, onClick: () => void act("voice_discard") }],
        })}>移除</button>}
        <span className="grow" />
        {canPublish(job.state) && v.canEdit && (
          <button className={"btn " + (v.settings.isProduction ? "red" : "primary")} disabled={job.files.length === 0} onClick={() => ask({
            title: `發佈到「${host}」?`,
            message: publishMessage(job.files, v.settings.isProduction, host),
            buttons: [{ label: `發佈 ${job.files.filter((f) => f.publish !== "ok").length} 份旁白清單`, danger: v.settings.isProduction, primary: !v.settings.isProduction,
              onClick: () => void run(() => action("voice_publish", { id: job.id, confirm: true }), "已發佈,讀回比對一致").finally(after) }],
          })}>
            <SIcon name="paperplane.fill" size={12} />發佈到「{host}」
          </button>
        )}
        {canPublish(job.state) && !v.canEdit && <span className="caption muted">只有組織管理員能發佈</span>}
      </div>
      {dlg}{toastEl}
    </Card>
  );
}

/** 展開才讀的詳情:每個檔案的 diff、每段新音檔的試聽、代理的紀錄 */
function JobDetailView({ id, rev }: { id: string; rev: string }) {
  // rev(更新時間)放進參數:工作有變(發佈失敗記下每個檔案的結果、狀態換了)就重讀詳情
  const [d, err] = useActionQuery<JobDetail>("voice_job", { id, rev });
  if (err && !d) return <div className={"caption row gap4 " + css.err}><SIcon name="exclamationmark.triangle.fill" size={12} />{err}</div>;
  if (!d) return <div className="caption muted">讀取中…</div>;
  return (
    <div className="col gap8">
      {d.files.map((f) => (
        <details key={f.path} className={disclosureClass.native}>
          <summary>
            <span className={"row gap8 wrap " + css.summaryRow}>
              <span className="mono">{shortPath(f.path)}</span>
              <Pill text={f.isNew ? "新檔" : "更新"} color={f.isNew ? "teal" : "blue"} />
              {f.course && f.lesson && <span className="caption muted">{f.course} / {f.lesson}</span>}
              <span className="caption muted">{(f.size / 1024).toFixed(1)} KiB</span>
              {f.publish === "ok" ? <Pill text="已發佈" color="green" icon="checkmark" /> : f.publish ? <span title={f.publish}><Pill text="失敗" color="red" icon="xmark" /></span> : null}
            </span>
          </summary>
          {f.publish && f.publish !== "ok" && <div className={"caption c-warn " + css.selectable}>{f.publish}</div>}
          <DiffView diff={f.diff} truncated={f.diffTruncated} />
        </details>
      ))}
      {d.audio.length > 0 && (
        <div className={"col gap4 " + css.clips}>
          <span className={css.bold}>新音檔試聽(直接從 Google Cloud Storage 播放)</span>
          {d.audio.map((a, i) => (
            <div key={a.url + i} className="row gap8 caption">
              <span className={"muted num " + css.clipLen}>{a.seconds.toFixed(1)} 秒</span>
              <span className={css.selectable}>{a.segment}</span>
              {playableAudio(a.url) ? <audio className={css.audio} controls preload="none" src={a.url} /> : <span className="muted">(網址不是 storage.googleapis.com,不播放)</span>}
            </div>
          ))}
        </div>
      )}
      {d.log && (
        <details className={disclosureClass.native}>
          <summary>代理的紀錄</summary>
          <pre className={css.diff + " " + css.logPre}>{d.log}</pre>
        </details>
      )}
    </div>
  );
}

function DiffView({ diff, truncated }: { diff: string; truncated?: boolean }) {
  const lines = diffLines(diff);
  if (lines.length === 0) return <span className="caption muted">內容沒有變動</span>;
  return (
    <>
      <pre className={css.diff}>
        {lines.map((l, i) => <span key={i} className={css.diffLine + " " + (l.kind === "add" ? css.add : l.kind === "del" ? css.del : l.kind === "hunk" ? css.hunk : "")}>{l.text}</span>)}
      </pre>
      {truncated && <span className="caption muted">diff 太長,只顯示前面的部分</span>}
    </>
  );
}

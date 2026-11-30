// 粉絲專頁的草稿分頁:清單(跟著即時更新重讀)、編輯、發佈與排程、發佈結果不明時的人工確認。
// 衝突處理(別人或 AI 同時改)的規則在 draftSync.ts;後端用 version 擋掉舊版本的寫入(409)。
import { useEffect, useRef, useState, type ReactNode } from "react";
import { action, ApiError, uploadImage, useActionQuery, useRun } from "../../api";
import { Banner } from "../../components/Callout";
import { Card } from "../../components/Card";
import { useConfirm } from "../../components/Confirm";
import { Pill } from "../../components/Pill";
import { dateTime, relative } from "../../lib/format";
import { attachmentSrc } from "../../server/scope";
import { blank, fromDraft, loaded, syncDraft, type Edit, type EditState } from "./draftSync";
import { attachmentId, draftTitle, localInputToIso, resolveDialog, scheduleDue, scheduleProblem, STATE_COLOR, STATE_LABEL, unlinkedSchedule, type Draft, type DraftList, type ResolveOutcome } from "./model";
import css from "./facebook.module.css";

const LIST_LIMIT = 100;

type Props = { pageId: string; pages: { id: string; name: string }[]; canPublish: boolean; orgId: string };

export function DraftsPanel({ pageId, pages, canPublish, orgId }: Props) {
  const q = useActionQuery<DraftList>("fb_drafts", { state: "all", limit: LIST_LIMIT });
  const [state, setState] = useState<EditState>(() => loaded(blank(pageId)));
  const { edit } = state;
  const [dlg, ask] = useConfirm();
  const { busy, error, run, setError } = useRun();
  const [when, setWhen] = useState("");
  const [uploading, setUploading] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  const all = q.data?.drafts ?? [];
  const drafts = all.filter((d) => d.pageId === pageId);
  const saved = all.find((d) => d.id === edit.id); // 從全部草稿找:切到別的專頁時,編輯中的草稿仍照它的狀態鎖住
  // 清單裡出現過又不見了才算被刪(剛新增、清單還沒重讀的不算;超過清單上限的也不算)
  const seen = useRef(new Set<string>());
  all.forEach((d) => seen.current.add(d.id));
  const complete = !!q.data && q.data.total <= all.length && seen.current.has(edit.id ?? "");
  const sync = syncDraft(state, saved, complete);
  const stale = sync.kind === "conflict" || sync.kind === "deleted";
  const locked = !!saved && saved.state !== "draft"; // 發佈中、結果不明、已排程或已發佈的草稿只能看
  useEffect(() => { // 用最新的 state 再算一次:不能蓋掉剛打的字
    if (sync.kind !== "adopt") return;
    setState((s) => { const r = syncDraft(s, saved, complete); return r.kind === "adopt" ? r.state : s; });
  });
  useEffect(() => { if (!edit.id) setState((s) => ({ ...s, edit: { ...s.edit, pageId } })); }, [pageId, edit.id]);
  const set = (p: Partial<Edit>) => setState((s) => ({ ...s, edit: { ...s.edit, ...p } }));
  const pick = (d?: Draft) => { setError(undefined); setWhen(""); setState(loaded(d ? fromDraft(d) : blank(pageId))); };

  const body = () => ({ id: edit.id, version: edit.version, pageId: edit.pageId, message: edit.message, link: edit.link, imageAttachment: edit.image, proposedTime: localInputToIso(edit.proposed), source: edit.source });
  /** 存好,回傳草稿(新的會拿到 id)。版本不符時重讀,畫面上打的字保留 */
  const save = async (): Promise<Draft> => {
    try {
      const d = await action<Draft>("fb_draft_save", body());
      setState(loaded(fromDraft(d)));
      q.reload();
      return d;
    } catch (e) {
      if (!(e instanceof ApiError) || e.status !== 409) throw e;
      q.reload();
      throw new ApiError("草稿在別處有變動,沒有儲存;已重新讀取最新版本。", 409);
    }
  };
  const publish = (schedule: boolean) => {
    const iso = schedule ? localInputToIso(when) : "";
    const problem = schedule ? scheduleProblem(iso, Date.now()) : undefined;
    if (problem) { setError(problem); return; }
    const page = pages.find((p) => p.id === edit.pageId)?.name ?? edit.pageId;
    ask({
      title: schedule ? `排程到「${page}」?` : `立即發佈到「${page}」?`,
      message: `${edit.message.slice(0, 200) || edit.link || "(圖片)"}\n\n${schedule ? `Facebook 會在 ${dateTime(iso)} 發佈;時間到之前可以在「排程」分頁取消。` : "發佈後會馬上出現在粉絲專頁上,omixor 不能收回。"}\n動作會記錄你的名字。`,
      buttons: [{ label: schedule ? "排程" : "發佈", primary: true, onClick: () => void run(async () => {
        const d = await save();
        try {
          await action("fb_draft_publish", { id: d.id, version: d.version, confirm: true, ...(schedule ? { when: iso } : {}) });
        } finally {
          q.reload(); // 失敗也要重讀:草稿可能變成結果不明
        }
        pick();
      }) }],
    });
  };
  const remove = () => ask({
    title: "刪除這份草稿?", message: draftTitle({ message: edit.message, link: edit.link, imageAttachment: edit.image }),
    buttons: [{ label: "刪除", danger: true, onClick: () => void run(async () => { await action("fb_draft_delete", { id: edit.id }); pick(); q.reload(); }) }],
  });
  const resolve = (outcome: ResolveOutcome) => {
    if (!saved) return;
    const { title, message, button } = resolveDialog(saved, outcome, Date.now());
    ask({
      title, message,
      buttons: [{ label: button, primary: true, onClick: () => void run(async () => {
        const d = await action<Draft>("fb_draft_resolve", { id: edit.id, outcome, confirm: true });
        pick(d);
        q.reload();
      }) }],
    });
  };
  const upload = async (f?: File) => {
    if (!f) return;
    setUploading(true);
    setError(undefined);
    try { const url = await uploadImage(f); set({ image: attachmentId(url), imageUrl: url }); }
    catch (e: any) { setError(String(e?.message ?? e)); }
    finally { setUploading(false); }
  };

  return (
    <div className={css.layout}>
      <Card title="草稿" right={<button className="btn" onClick={() => pick()}>新增</button>}>
        {q.error ? <Banner>{q.error}</Banner> : !q.data ? <span className="muted">讀取中…</span> : drafts.length === 0 ? <span className="muted">這個專頁還沒有草稿</span> : (
          <div className="col gap6">
            {drafts.map((d) => (
              <button key={d.id} className={"btn " + css.draftRow + (d.id === edit.id ? " " + css.on : "")} onClick={() => pick(d)}>
                <div className="col gap4">
                  <span>{draftTitle(d)}</span>
                  <span className="caption muted">{STATE_LABEL[d.state] ?? d.state} · {d.createdBy} · {relative(d.updatedAt)}{d.state === "draft" && d.error ? " · 發佈失敗" : ""}</span>
                </div>
              </button>
            ))}
          </div>
        )}
      </Card>
      <Card title={edit.id ? "編輯草稿" : "新草稿"} right={saved && <Pill text={STATE_LABEL[saved.state] ?? saved.state} color={STATE_COLOR[saved.state] ?? "secondary"} />}>
        <div className="col gap8">
          {sync.kind === "conflict" && (
            <Conflict server={sync.server}
              onLoad={() => setState(loaded(fromDraft(sync.server)))}
              onKeep={() => setState({ edit: { ...edit, version: sync.server.version }, base: fromDraft(sync.server) })} />
          )}
          {sync.kind === "deleted" && (
            <Banner>
              <span>這份草稿已被刪除。你打的內容還在。 </span>
              <button className="btn" onClick={() => setState({ edit: { ...edit, id: undefined, version: undefined }, base: blank(edit.pageId) })}>改存成新草稿</button>
            </Banner>
          )}
          {saved?.state === "draft" && saved.error && <Banner>{`上次發佈失敗:${saved.error}`}</Banner>}
          {saved?.state === "unconfirmed" && <Unconfirmed detail={saved.error} canPublish={canPublish} busy={busy} onResolve={resolve} />}
          {saved && unlinkedSchedule(saved) && <UnlinkedSchedule draft={saved} canPublish={canPublish} busy={busy} onResolve={resolve} />}
          {error && <Banner>{error}</Banner>}
          {locked && saved!.state !== "unconfirmed" && !unlinkedSchedule(saved!) && <div className="caption muted">{lockedText(saved!)}</div>}
          <label className="col gap4"><span className="caption muted">專頁</span>
            <select className="select" value={edit.pageId} disabled={locked} onChange={(e) => set({ pageId: e.target.value })}>
              {pages.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select>
          </label>
          <label className="col gap4"><span className="caption muted">文字</span>
            <textarea className={"input " + css.textarea} value={edit.message} disabled={locked} placeholder="貼文內容" onChange={(e) => set({ message: e.target.value })} />
          </label>
          <label className="col gap4"><span className="caption muted">連結(選填)</span>
            <input className="input" value={edit.link} disabled={locked} placeholder="https://" spellCheck={false} onChange={(e) => set({ link: e.target.value })} />
          </label>
          <div className="col gap4">
            <span className="caption muted">圖片(選填)</span>
            {edit.imageUrl && <img className={css.preview} src={attachmentSrc(edit.imageUrl, orgId)} alt="圖片預覽" />}
            {!locked && (
              <div className="row gap8">
                <button className="btn" disabled={uploading} onClick={() => fileRef.current?.click()}>{uploading ? "上傳中…" : edit.image ? "更換圖片" : "選擇圖片"}</button>
                {edit.image && <button className="btn" onClick={() => set({ image: "", imageUrl: "" })}>移除</button>}
              </div>
            )}
            <input ref={fileRef} type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; void upload(f); }} />
          </div>
          {!locked && (
            <div className="row gap8 wrap">
              <button className="btn primary" disabled={busy || stale} onClick={() => void run(save)}>儲存草稿</button>
              {edit.id && <button className="btn danger" disabled={busy || stale} onClick={remove}>刪除</button>}
            </div>
          )}
          {!locked && (canPublish ? (
            <Publisher busy={busy || stale} when={when} setWhen={setWhen} proposed={edit.proposed} onNow={() => publish(false)} onSchedule={() => publish(true)} />
          ) : <div className="caption muted">只有組織管理員能發佈與排程;儲存草稿後請管理員處理。</div>)}
        </div>
      </Card>
      {dlg}
    </div>
  );
}

function lockedText(d: Draft): string {
  if (d.state === "publishing") return "發佈中,等結果出來才能修改。";
  if (d.state === "scheduled") return `已排程 ${dateTime(d.scheduledAt)};要改請先到「排程」分頁取消。`;
  return "已發佈,不能再修改。";
}

/** 別人(或 AI)和你同時改了這份草稿 */
function Conflict({ server, onLoad, onKeep }: { server: Draft; onLoad: () => void; onKeep: () => void }) {
  return (
    <Banner>
      <div className="col gap8">
        <span>這份草稿剛在別處被修改(其他成員或 AI)。你打的內容還在,還沒有儲存。</span>
        <span className={"caption " + css.pre + " " + css.selectable}>{`對方的版本:${draftTitle(server)}\n${server.message.slice(0, 500)}`}</span>
        <div className="row gap8 wrap">
          <button className="btn" onClick={onLoad}>載入對方的版本(放棄我的修改)</button>
          {server.state === "draft" && <button className="btn" onClick={onKeep}>保留我的內容(儲存時覆蓋對方)</button>}
        </div>
      </div>
    </Banner>
  );
}

/** 發佈結果不明:要人到 Facebook 看過才能決定 */
function Unconfirmed({ detail, canPublish, busy, onResolve }: { detail: string; canPublish: boolean; busy: boolean; onResolve: (o: ResolveOutcome) => void }) {
  return (
    <Banner>
      <div className="col gap8">
        <span>發佈結果不明:Facebook 沒有確認有沒有收到這則貼文。為了避免重複貼文,這份草稿先鎖住。請到專頁和「排程」分頁確認。</span>
        {detail && <span className={"caption " + css.selectable}>{detail}</span>}
        {canPublish ? (
          <div className="row gap8 wrap">
            <button className="btn" disabled={busy} onClick={() => onResolve("published")}>已經在 Facebook 上…</button>
            <button className="btn" disabled={busy} onClick={() => onResolve("retry")}>Facebook 上沒有,可以重發…</button>
          </div>
        ) : <span className="caption">請組織管理員確認。</span>}
      </div>
    </Banner>
  );
}

/** 人工確認成排程的草稿:沒有貼文編號,取消或發出之後要在這裡收掉 */
function UnlinkedSchedule({ draft, canPublish, busy, onResolve }: { draft: Draft; canPublish: boolean; busy: boolean; onResolve: (o: ResolveOutcome) => void }) {
  return (
    <Banner>
      <div className="col gap8">
        <span>{`已排程 ${dateTime(draft.scheduledAt)}(人工確認的,沒有貼文編號,草稿不會自動更新)。要改或取消:先到「排程」分頁取消貼文,再回這裡收回草稿。`}</span>
        {canPublish ? (
          <div className="row gap8 wrap">
            <button className="btn" disabled={busy} onClick={() => onResolve("retry")}>已取消或 Facebook 上沒有,回到草稿…</button>
            {scheduleDue(draft, Date.now()) && <button className="btn" disabled={busy} onClick={() => onResolve("published")}>已經發出去了…</button>}
          </div>
        ) : <span className="caption">請組織管理員處理。</span>}
      </div>
    </Banner>
  );
}

/** 立即發佈與排程(只有組織管理員看得到;按下去一定先跳確認框) */
function Publisher({ busy, when, setWhen, proposed, onNow, onSchedule }: { busy: boolean; when: string; setWhen: (v: string) => void; proposed: string; onNow: () => void; onSchedule: () => void }): ReactNode {
  return (
    <div className="col gap8">
      <div className="row gap8 wrap">
        <button className="btn" disabled={busy} onClick={onNow}>立即發佈…</button>
        <input className={"input " + css.when} type="datetime-local" value={when} aria-label="排程時間" onChange={(e) => setWhen(e.target.value)} />
        <button className="btn" disabled={busy || !when} onClick={onSchedule}>排程發佈…</button>
        {proposed && !when && <button className="btn link" onClick={() => setWhen(proposed)}>用建議時間</button>}
      </div>
      <span className="caption muted">排程時間要在 10 分鐘到 75 天之後(你的本地時間);發佈與排程都會記錄你的名字。</span>
    </div>
  );
}

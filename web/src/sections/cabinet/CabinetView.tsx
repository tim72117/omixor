// 文件櫃:依這個組織自訂的文件櫃結構(區塊/頁籤)放純文字文件;每個位置標出哪些角色可以讀寫(Swift 的 CabinetView)。
// 專案:左上切換「未分專案」(原本的組織文件櫃)或組織的某個專案,每個專案各自一份結構與文件(server/cabinet.ts);文件可以搬到別的專案
// 選中的文件以網址為準(docRoute.ts);專案與區塊由那份文件推出來
import { useEffect, useRef, useState } from "react";
import { useQuery, useRun } from "../../api";
import { agentsQuery } from "../../server/agents";
import { orgsQuery } from "../../server/orgs";
import { createDoc, deleteDoc, docTemplate, getDoc, projectCabinetQuery, updateDoc, type DocContent } from "../../server/cabinet";
import { AgentAvatar, AuthorIcon } from "../../components/Avatar";
import { AutoTextarea } from "../../components/AutoTextarea";
import { Banner } from "../../components/Callout";
import { ColumnToggle, shortTitle, useCollapsed } from "../../components/ColumnToggle";
import { EmptyState } from "../../components/EmptyState";
import { ErrorText } from "../../components/ErrorText";
import { Icon } from "../../components/Icon";
import { iconButtonClass } from "../../components/IconButton";
import { Markdown } from "../../components/Markdown";
import { Modal, ModalTitle } from "../../components/Modal";
import { Pill } from "../../components/Pill";
import { SearchField } from "../../components/SearchField";
import { useDirectory } from "../../lib/directory";
import type { DocPageTemplate } from "../../lib/docPage";
import { useStored } from "../../lib/hooks";
import { routeStore, useRouteParam, type SetMode } from "../../lib/nav";
import { DOC_ACCESS_LABEL, agentAccess, tabTitle, type Agent, type CabinetDoc, type CabinetSection, type CabinetTab, type DocAccess, type Project } from "../../models";
import { relative } from "../../lib/format";
import type { SectionProps } from "../index";
import { useIsOrgAdmin } from "../development/issueApi";
import { CabinetLayoutEditor } from "./CabinetLayoutEditor";
import { layoutHint } from "./layoutSource";
import { DocConflict } from "./DocConflict";
import { DocFrame } from "./DocFrame";
import { detailDoc, loadEditBase, saveEdit, type EditBase } from "./docEdit";
import { DOC_PARAM, ORG_PARAM, docIdOf, docParams, docRouteStep, readDocRoute } from "./docRoute";
import { ProjectBar, projectLabel } from "./ProjectBar";
import css from "./cabinet.module.css";

export default function CabinetView({ focusId, clearFocus }: SectionProps) {
  // 選的專案(空字串 = 未分專案);記在瀏覽器,換組織後專案不存在就回到未分專案
  const [project, setProject] = useStored<string>("omixor.cabinet.project", "");
  const { data, error: err } = useQuery(projectCabinetQuery(project), { topics: ["cabinet", "orgs"] });
  const { data: agentsView } = useQuery(agentsQuery, { topics: ["orgs"] });
  const layout = Array.isArray(data?.layout) ? data!.layout : [];
  const docs = Array.isArray(data?.docs) ? data!.docs : [];
  const projects: Project[] = Array.isArray(data?.projects) ? data!.projects : [];
  // 畫面上的結構與文件屬於哪個專案(切換時新的結果回來前,還是上一個專案的)
  const shown = data?.project ?? "";
  // 要切過去的文件(網址指到的、或剛搬到別的專案):等那個專案的資料回來再切到它的區塊
  const [pending, setPending] = useState<string>();
  const agents = Array.isArray(agentsView?.agents) ? agentsView!.agents : [];
  const [node, setNode] = useState("overview");
  // 選中的文件在網址上;revealed 是畫面已經照著切過去(或正在切)的那份
  const [docParam] = useRouteParam(DOC_PARAM);
  const [orgParam] = useRouteParam(ORG_PARAM);
  const { data: orgs } = useQuery(orgsQuery);
  const { id: selectedDoc, otherOrg } = readDocRoute(docParam, orgParam, orgs?.current);
  const revealed = useRef<string>();
  // 向伺服器問不到的文件(刪掉了、看不到、讀取失敗)
  const [missing, setMissing] = useState<{ id: string; error?: string }>();
  // 編輯中的文件(DocDetail 回報)
  const [editingDoc, setEditingDoc] = useState<CabinetDoc>();
  const [query, setQuery] = useState("");
  // 開「新增文件」時的目標;之後專案變了(被刪除、被移出)不跟著改,免得寫進別的專案
  const [creating, setCreating] = useState<NewDocTarget>();
  const [editingLayout, setEditingLayout] = useState(false);
  const canEditLayout = useIsOrgAdmin(); // 存結構要組織管理員(核心判斷),按鈕只給管理員
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  // 左兩欄各自可以縮小(記在瀏覽器):目錄只留前兩個字,文件列表只留編號,內文區就有更多寬度
  const [navMini, toggleNav] = useCollapsed("omixor.cabinet.navMini");
  const [docsMini, toggleDocs] = useCollapsed("omixor.cabinet.docsMini");

  const section = layout.find((s) => s.id === node) ?? layout.find((s) => s.tabs.some((t) => t.path === node));
  const tab = node.startsWith("/") ? section?.tabs.find((t) => t.path === node) : undefined;
  useEffect(() => { if (layout.length && !section) { setNode(layout[0].id); } }, [layout.map((s) => s.id).join(","), section]);
  // 結構草稿屬於開啟時的專案:專案變了就關掉
  useEffect(() => setEditingLayout(false), [shown]);
  // 只在文件櫃頁寫網址:非同步動作完成時人可能已經換頁了
  const writeDoc = (id: string | undefined, mode: SetMode) => {
    if (routeStore.getSnapshot().route?.section === "cabinet") routeStore.setParams(docParams(id, orgs?.current), mode);
  };
  // 使用者自己切到別的地方:放掉編輯中的那份。上一頁、貼網址、刪除、專案不見不走這裡,編輯器留著
  const select = (id?: string, mode: SetMode = "push") => {
    if (id !== editingDoc?.id) setEditingDoc(undefined);
    revealed.current = id;
    writeDoc(id, mode);
  };
  // 選的專案已經不在了(被刪除、換了組織):回到未分專案
  useEffect(() => {
    if (data && !data.projectsError && project && data.project === project && !projects.some((p) => p.id === project)) setProject("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data, project]);
  // 選的專案在伺服器上找不到(換了組織、別人刪掉了、被移出受限專案):回到未分專案,不留著之前讀到的內容
  useEffect(() => {
    if (err && project && err.includes("找不到專案")) setProject("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [err, project]);
  // 從其他頁跳過來、或舊連結(#/cabinet/DOC-3):換成網址上的選中文件,不多記一筆歷史
  useEffect(() => {
    if (!focusId) return;
    const id = docIdOf(focusId);
    if (id) writeDoc(id, "replace"); else clearFocus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId]);
  // 網址上的文件變了(載入、上一頁、下一頁、連結):切到它;不在目前的專案就問伺服器它在哪個專案
  const busy = editingLayout || !!creating;
  useEffect(() => {
    const step = docRouteStep({ id: selectedDoc, revealed: revealed.current, editing: editingDoc?.id, busy });
    if (step === "restore") writeDoc(editingDoc!.id, "replace");
    if (step === "reset") revealed.current = undefined;
    if (step !== "reveal" || !data) return;
    const id = selectedDoc!;
    revealed.current = id;
    setMissing(undefined);
    if (shown === project && docs.some((x) => x.id === id)) { setPending(id); return; }
    // 讀取失敗(網路暫時斷線之類)不算切過去了:放掉 revealed,之後重新整理畫面或再導向同一份時才會重試
    const failed = (e: unknown) => {
      if (revealed.current !== id) return;
      revealed.current = undefined;
      setMissing({ id, error: String((e as Error)?.message ?? e) });
    };
    getDoc(id).then((d) => {
      if (revealed.current !== id) return; // 等回應時又切到別的了
      if (!d) return setMissing({ id });
      setProject(d.project ?? "");
      setPending(d.id);
    }, failed);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedDoc, editingDoc?.id, busy, data ? 1 : 0]);
  useEffect(() => {
    if (!pending || !data || data.project !== project) return;
    if (pending !== revealed.current) return setPending(undefined); // 使用者已經切到別的了
    const d = docs.find((x) => x.id === pending);
    if (!d) return;
    // 正在看整個區塊時清單裡已經有它,不跳到頁籤(上一頁 / 下一頁不會把清單換掉)
    if (node !== d.section) setNode(d.tab ?? d.section);
    if (d.tab) setExpanded((e) => new Set([...e, d.section]));
    writeDoc(d.id, "replace"); // 舊連結沒帶組織的在這裡補上
    setPending(undefined);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pending, data]);
  const switchProject = (id: string) => { if (id !== project) { setProject(id); select(undefined); setQuery(""); } };
  // 搬到別的專案:還是同一份(網址不變),跟著它換專案
  const follow = (target: string, id: string) => {
    if (target !== project) { setProject(target); setQuery(""); }
    revealed.current = id;
    setPending(id);
  };

  // 依畫面上結構所屬的專案(shown)算權限:切換中新資料還沒回來時,結構還是上一個專案的
  const readers = (s: string, t?: string): [Agent, DocAccess][] =>
    agents.flatMap((a) => { const acc = agentAccess(a, s, t, shown); return acc ? [[a, acc] as [Agent, DocAccess]] : []; });
  const q = query.trim().toLowerCase();
  const list = docs.filter((d) => (tab ? d.tab === node : d.section === section?.id) && (!q || d.title.toLowerCase().includes(q) || d.body.toLowerCase().includes(q)))
    .sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
  const { doc: sel, gone } = detailDoc(docs, selectedDoc, editingDoc);

  // 編輯中讀不到文件櫃(專案被刪、被移出)時不能整頁換掉,否則編輯器跟著卸載
  if (!editingDoc && !data && err) return <EmptyState title="讀不到文件櫃" icon="exclamationmark.triangle" message={err} />;
  if (!editingDoc && !data) return <div className={"muted " + css.loading}>載入中…</div>;
  // 讀不到選的專案(例如剛被刪除):留著專案切換,讓人選別的
  const failed = err && data?.project !== project;
  // 右側沒有文件可顯示時要說什麼
  const otherOrgName = orgs?.orgs.find((o) => o.id === otherOrg)?.name ?? otherOrg;
  const blank = otherOrg ? { title: "這個連結是別的組織的文件", message: `切換到組織「${otherOrgName}」後會打開。` }
    : missing && missing.id === selectedDoc ? { title: `打不開 ${missing.id}`, message: missing.error ?? "這份文件不存在、已經被刪除,或你不能讀取它。" }
    : { title: "選一份文件", message: `${projectLabel(shown, projects)}的文件櫃依區塊與頁籤分類(${layoutHint(canEditLayout)})。每個角色可以在「AI 自動化 › 虛擬角色 › 編輯」設定能讀寫哪些區塊。` };

  const nodeRow = (title: string, icon: string, count: number, rs: [Agent, DocAccess][], id: string, indent: number, toggle?: () => void, open?: boolean) => (
    <div key={id} className={css.node + (indent ? " " + (navMini ? css.miniIndent : css.indent) : "") + (node === id ? " " + css.on : "")} title={navMini ? title : undefined}
      onClick={() => { setNode(id); select(undefined); }}>
      {navMini ? null : toggle ? (
        <button className={css.toggle} onClick={(e) => { e.stopPropagation(); toggle(); }}>
          <span className={css.chevron + (open ? " " + css.open : "")}><Icon name="chevron.right" size={10} /></span>
        </button>
      ) : <span className={css.spacer} />}
      <Icon name={icon} size={13} className="muted" />
      <span className="ellipsis grow">{navMini ? shortTitle(title) : title}</span>
      {!navMini && <span className="row">
        {rs.slice(0, 4).map(([a, acc]) => (
          <span key={a.id} title={`${a.name}:${DOC_ACCESS_LABEL[acc]}`} className={css.reader + (acc === "write" ? "" : " " + css.readOnly)}><AgentAvatar agent={a} size={14} /></span>
        ))}
      </span>}
      {!navMini && count > 0 && <span className="caption muted num">{count}</span>}
    </div>
  );

  return (
    <div className={"split " + css.split}>
      <div className={"split-list " + css.nav + (navMini ? " " + css.mini : "")}>
        {navMini
          ? <div className={css.miniTop}>
              <ColumnToggle collapsed onToggle={toggleNav} what="文件目錄欄" />
              <button className={iconButtonClass.normal} title={`專案:${projectLabel(project, projects)}(按一下展開來切換)`} onClick={toggleNav}><Icon name="square.stack.3d.up" size={14} /></button>
            </div>
          : <ProjectBar project={project} projects={projects} projectsError={data?.projectsError} onChange={switchProject}
              trailing={<ColumnToggle collapsed={false} onToggle={toggleNav} what="文件目錄欄" />} />}
        {failed && <div className={css.failed}><ErrorText>{err}</ErrorText></div>}
        {data?.error && shown === "" && <div className={"caption " + css.layoutError + " " + css.orange}>{data.error}</div>}
        <div className={"grow " + css.tree}>
          {layout.map((s) => {
            const open = navMini || expanded.has(s.id); // 縮小時目錄全部攤開(沒有展開按鈕)
            const toggle = () => setExpanded((e) => { const n = new Set(e); if (n.has(s.id)) n.delete(s.id); else n.add(s.id); return n; });
            return (
              <div key={s.id}>
                {nodeRow(s.label, "folder", docs.filter((d) => d.section === s.id).length, readers(s.id), s.id, 0, s.tabs.length ? toggle : undefined, open)}
                {open && s.tabs.map((t) => nodeRow(tabTitle(t), "doc.text", docs.filter((d) => d.tab === t.path).length, readers(s.id, t.path), t.path, 18))}
              </div>
            );
          })}
        </div>
        {canEditLayout && !navMini && <div className={css.navFoot}>
          <button className="btn link" onClick={() => setEditingLayout(true)}><Icon name="slider.horizontal.3" size={12} />編輯結構</button>
        </div>}
      </div>
      <div className={"split-list " + css.docs + (docsMini ? " " + css.mini : "")}>
        <div className={"col gap8 " + css.docsHead}>
          <div className={"row " + (docsMini ? css.miniHead : "")}>
            {!docsMini && <span className={"ellipsis grow " + css.docsTitle}>{tab ? tabTitle(tab) : section?.label}</span>}
            {!docsMini && <button className={iconButtonClass.normal} title="新增文件" onClick={() => section && setCreating({ project: shown, section, tab })}><Icon name="plus" size={14} /></button>}
            <ColumnToggle collapsed={docsMini} onToggle={toggleDocs} what="文件列表欄" />
          </div>
          {!docsMini && <span className="mono caption muted">位置 {tab?.path ?? section?.path ?? ""}</span>}
          {!docsMini && (() => {
            const rs = readers(section?.id ?? "", tab?.path);
            return rs.length ? <span className="caption muted">{rs.map(([a, acc]) => `${a.name}(${acc === "write" ? "讀寫" : "讀"})`).join("、")}</span>
              : <span className="caption muted">沒有角色可以存取這裡</span>;
          })()}
          {!docsMini && <SearchField value={query} onChange={setQuery} placeholder="搜尋標題、內文" />}
        </div>
        {list.length === 0 ? (docsMini ? null : <EmptyState title="沒有文件" icon="doc" message="按 + 新增,或讓有權限的角色用 MCP 的 doc_save 寫進來。" />) : list.map((d) => docsMini ? (
          <div key={d.id} className={"list-item" + (selectedDoc === d.id ? " on" : "")} title={d.title} onClick={() => select(d.id)}>
            <span className="mono caption">{d.id}</span>
          </div>
        ) : (
          <div key={d.id} className={"list-item" + (selectedDoc === d.id ? " on" : "")} onClick={() => select(d.id)}>
            <span>{d.title}</span>
            <span className="row gap6 caption">
              <span className="mono muted">{d.id}</span><AuthorIcon author={d.author} size={14} />
              {!tab && d.tab && <span className="muted ellipsis">{(() => { const t = section?.tabs.find((x) => x.path === d.tab); return t ? tabTitle(t) : ""; })()}</span>}
              <span className="grow" /><span className={"muted " + css.none}>{relative(d.updatedAt)}</span>
            </span>
          </div>
        ))}
      </div>
      <div className="split-detail">
        {sel ? <DocDetail key={sel.id} doc={sel} gone={gone} onEditing={setEditingDoc} layout={layout} projects={projects} version={docs.map((d) => d.updatedAt).sort().at(-1) ?? ""} onDeleted={() => select(undefined, "replace")} onMoved={follow} />
          : <EmptyState icon="doc.text" {...blank} />}
      </div>
      {creating && <NewDocSheet {...creating} stale={creating.project !== shown} projects={projects} onClose={() => setCreating(undefined)} onCreated={select} />}
      {editingLayout && <CabinetLayoutEditor project={shown} projectName={shown ? projectLabel(shown, projects) : undefined} cabinet={data} loadError={err} onClose={() => setEditingLayout(false)} />}
    </div>
  );
}

export function docLocation(d: CabinetDoc, layout: CabinetSection[]): string {
  const s = layout.find((x) => x.id === d.section);
  const t = s?.tabs.find((x) => x.path === d.tab) ?? layout.flatMap((x) => x.tabs).find((x) => x.path === d.tab);
  const sl = s?.label ?? d.section;
  return t ? `${sl} › ${tabTitle(t)}` : sl;
}

/** 文件開頭的欄位(--- 之間的 key: value);沒有範本時顯示成一行小字,內文照舊用 Markdown */
function frontMatter(body: string): { meta: [string, string][]; rest: string } {
  const lines = body.replace(/\r/g, "").split("\n");
  const end = lines[0] === "---" ? lines.indexOf("---", 1) : -1;
  if (end < 0) return { meta: [], rest: body };
  const meta = lines.slice(1, end).map((l) => [l.slice(0, l.indexOf(":")).trim(), l.slice(l.indexOf(":") + 1).trim()] as [string, string])
    .filter(([k], i) => k && lines[i + 1].includes(":")).sort((a, b) => (a[0] < b[0] ? -1 : 1));
  return { meta, rest: lines.slice(end + 1).join("\n") };
}

function DocDetail({ doc, gone, onEditing, layout, projects, version, onDeleted, onMoved }: { doc: CabinetDoc; gone: boolean; onEditing: (doc?: CabinetDoc) => void; layout: CabinetSection[]; projects: Project[]; version: string; onDeleted: () => void; onMoved: (project: string, id: string) => void }) {
  const [template, setTemplate] = useState<DocPageTemplate | null>(null);
  useEffect(() => {
    let live = true;
    docTemplate(doc.id).then((r) => live && setTemplate(r?.template ?? null), () => live && setTemplate(null));
    return () => { live = false; };
  }, [doc.id, doc.body, version]);
  const fm = frontMatter(doc.body);
  const dir = useDirectory();
  // 開始編輯時讀到的內容與版本(有值 = 編輯中);之後畫面重讀不會改它
  const [base, setBase] = useState<EditBase>();
  const [conflict, setConflict] = useState<DocContent>();
  const editing = !!base;
  useEffect(() => onEditing(editing ? doc : undefined), [editing, doc, onEditing]);
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [confirmDel, setConfirmDel] = useState(false);
  const [moving, setMoving] = useState(false);
  const { busy, error, run } = useRun();
  const startEdit = () => run(async () => {
    const b = await loadEditBase(doc.id);
    setTitle(b.title); setBody(b.body); setConflict(undefined); setBase(b);
  });
  const stopEdit = () => { setBase(undefined); setConflict(undefined); };
  const save = (overwrite?: string) => run(async () => {
    if (!base) return;
    const latest = await saveEdit(doc.id, base, { title, body }, overwrite);
    if (latest) setConflict(latest); else stopEdit();
  });
  const del = () => run(async () => { await deleteDoc(doc.id); onDeleted(); });
  return (
    <div className={css.doc}>
      <div className="row gap8 wrap">
        {editing ? <input className={"input " + css.titleInput} value={title} onChange={(e) => setTitle(e.target.value)} />
          : <span className={"page-title " + css.title}>{doc.title}</span>}
        <div className="actions">
        {editing ? (
          <>
            <button className="btn" onClick={stopEdit}>取消</button>
            <button className="btn primary" disabled={!title.trim() || busy} onClick={() => save()}>儲存</button>
          </>
        ) : (
          <>
            <button className="btn" disabled={busy} onClick={startEdit}>編輯</button>
            <button className="btn" title="搬到別的專案(或未分專案)" onClick={() => setMoving(true)}><Icon name="square.stack.3d.up" size={12} />搬到專案</button>
            <button className="btn danger" onClick={() => setConfirmDel(true)}>刪除</button>
          </>
        )}
        </div>
      </div>
      <div className="row gap8 wrap">
        {doc.project && <Pill text={projectLabel(doc.project, projects)} icon="square.stack.3d.up" color="blue" />}
        <Pill text={docLocation(doc, layout)} icon="folder" />
        {doc.tags.map((t) => <Pill key={t} text={t} icon="tag" />)}
        <AuthorIcon author={doc.author} size={16} />
        <span className="caption muted">{dir.authorName(doc.author)}</span>
        <span className="caption muted">{relative(doc.updatedAt)}</span>
      </div>
      {gone && <Banner>這份文件已經被刪除或搬走(也可能是你不再能讀取它)。你打的內容還在下面,需要保留請先複製。</Banner>}
      <ErrorText>{error}</ErrorText>
      {conflict && <DocConflict latest={conflict} busy={busy || !title.trim()} onOverwrite={() => save(conflict.version)} />}
      <div className="divider" />
      {editing ? <AutoTextarea monospace minRows={12} maxRows={30} value={body} onChange={setBody} />
        : template ? <DocFrame body={doc.body} template={template} />
        : doc.body ? (
          <>
            {fm.meta.length > 0 && <span className={"caption muted mono " + css.selectable}>{fm.meta.map(([k, v]) => `${k}: ${v}`).join(" · ")}</span>}
            <Markdown text={fm.rest} />
          </>
        ) : <span className="muted">沒有內文</span>}
      <Modal open={confirmDel} onClose={() => setConfirmDel(false)} width={380} title={`刪除「${doc.title}」?`}>
        <div className={"row gap8 " + css.end}>
          <button className="btn" onClick={() => setConfirmDel(false)}>取消</button>
          <button className="btn red" disabled={busy} onClick={del}>刪除</button>
        </div>
      </Modal>
      {moving && <MoveDocSheet doc={doc} projects={projects} onClose={() => setMoving(false)} onMoved={onMoved} />}
    </div>
  );
}

/** 把文件搬到別的專案(或未分專案):選目標專案,再選目標專案結構裡的區塊/頁籤(預設同名的位置) */
function MoveDocSheet({ doc, projects, onClose, onMoved }: { doc: CabinetDoc; projects: Project[]; onClose: () => void; onMoved: (project: string, id: string) => void }) {
  const from = doc.project ?? "";
  const targets = [{ id: "", name: "未分專案" }, ...projects].filter((p) => p.id !== from);
  const [target, setTarget] = useState(targets[0]?.id ?? "");
  const { data: cab, error: cabErr } = useQuery(projectCabinetQuery(target), { topics: ["cabinet"] });
  const tl = cab && cab.project === target && Array.isArray(cab.layout) ? cab.layout : undefined;
  // 位置:區塊 id,或「區塊 id\t頁籤網址」
  const [place, setPlace] = useState("");
  useEffect(() => {
    if (!tl) return;
    const sameTab = doc.tab && tl.find((s) => s.id === doc.section && s.tabs.some((t) => t.path === doc.tab));
    const sameSec = tl.find((s) => s.id === doc.section);
    setPlace(sameTab ? `${doc.section}\t${doc.tab}` : sameSec ? sameSec.id : tl[0]?.id ?? "");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tl ? target : "", tl?.length]);
  const { busy, error, run } = useRun();
  const move = () => run(async () => {
    const [section, tab] = place.split("\t");
    await updateDoc(doc.id, { project: target, section, ...(tab ? { tab } : {}) });
    onClose();
    onMoved(target, doc.id);
  });
  return (
    <Modal open onClose={onClose} width={480} title={`把「${doc.title}」搬到…`}>
      {targets.length === 0 ? <span className="muted">組織還沒有其他專案;先在左上的專案選單新增專案。</span> : (
        <>
          <label className="col gap4"><span className="caption muted">專案</span>
            <select className="select" value={target} onChange={(e) => { setTarget(e.target.value); setPlace(""); }}>
              {targets.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select>
          </label>
          <label className="col gap4"><span className="caption muted">放在</span>
            <select className="select" value={place} disabled={!tl || tl.length === 0} onChange={(e) => setPlace(e.target.value)}>
              {!tl && <option value="">載入中…</option>}
              {tl?.flatMap((s) => [
                <option key={s.id} value={s.id}>{s.label}</option>,
                ...s.tabs.map((t) => <option key={s.id + t.path} value={`${s.id}\t${t.path}`}>{"\u3000"}{s.label} › {tabTitle(t)}</option>),
              ])}
            </select>
          </label>
          {tl && tl.length === 0 && <span className={"caption " + css.orange}>這個專案的文件櫃還沒有區塊;要先由組織管理員在那個專案「編輯結構」。</span>}
          {cabErr && <ErrorText>{cabErr}</ErrorText>}
        </>
      )}
      <ErrorText>{error}</ErrorText>
      <div className={"row gap8 " + css.end}>
        <button className="btn" onClick={onClose}>取消</button>
        <button className="btn primary" disabled={busy || !targets.length || !place || !tl} onClick={move}>搬過去</button>
      </div>
    </Modal>
  );
}

type NewDocTarget = { project: string; section: CabinetSection; tab?: CabinetTab };

/** stale:畫面的專案已經不是開視窗時的那個,不能建立(打的內容留著可以複製) */
function NewDocSheet({ project, projects, section, tab, stale, onClose, onCreated }: NewDocTarget & { projects: Project[]; stale: boolean; onClose: () => void; onCreated: (id: string) => void }) {
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const { busy, error, run } = useRun();
  const create = () => run(async () => {
    const r = await createDoc({ ...(project ? { project } : {}), section: section.id, ...(tab ? { tab: tab.path } : {}), title: title.trim(), body });
    const id = r?.id;
    if (id) onCreated(id);
    onClose();
  });
  return (
    <Modal open onClose={onClose} width={600}>
      <ModalTitle>新增文件到「{project ? `${projectLabel(project, projects)} › ` : ""}{section.label}{tab ? ` › ${tabTitle(tab)}` : ""}」</ModalTitle>
      <input className="input" autoFocus placeholder="標題" value={title} onChange={(e) => setTitle(e.target.value)} />
      <AutoTextarea monospace minRows={9} maxRows={20} value={body} onChange={setBody} />
      {stale && <Banner>原本要新增到的專案已經切換或讀不到了,不能建立。需要保留的內容請先複製。</Banner>}
      <ErrorText>{error}</ErrorText>
      <div className="row gap8">
        <span className="caption muted grow">純文字,支援 Markdown</span>
        <button className="btn" onClick={onClose}>取消</button>
        <button className="btn primary" disabled={!title.trim() || busy || stale} onClick={create}>建立</button>
      </div>
    </Modal>
  );
}

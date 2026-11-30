// 開發進度 › Jira 匯入(plugin jira 的分頁,見 modules/jira/index.ts):設定組織的 Jira 連線(Cloud 用 email + API token,Server/DC 用個人存取權杖),
// 選專案後把 Issue(含留言與圖片)匯入目前組織。資料:view jira;動作:jira_setup / jira_projects / jira_import。
// 後端一次只匯入一頁(最多 100 筆),畫面照游標一頁一頁呼叫(每頁之間等後端閘門的間隔,可以按「停止」);
// 再匯入一次會更新同一筆(用 Jira 網址比對),不會重複。只讀 Jira,不會改 Jira 上的東西。設定與匯入都是組織管理員。
import { useEffect, useRef, useState } from "react";
import { action, useRun, useView } from "../../api";
import { Banner } from "../../components/Callout";
import { Check } from "../../components/Check";
import { EmptyState } from "../../components/EmptyState";
import { fieldClass } from "../../components/Field";
import { SIcon } from "../../components/SIcon";
import { addPage, emptyTotals, GAP_MS, isCloudURL, nextRequest, sameBase, type JiraView, type PageResult, type Project, type Totals } from "./model";
import css from "./jira.module.css";

export function JiraTab() {
  const [jira, err] = useView<JiraView>("jira", ["jira"]);
  const [editing, setEditing] = useState(false);
  if (err && !jira) return <EmptyState title="讀不到 Jira 設定" icon="square.and.arrow.down" message={err} />;
  if (!jira) return <EmptyState title="讀取中…" icon="square.and.arrow.down" />;
  if (!jira.canEdit) {
    return <EmptyState title="只有組織管理員能從 Jira 匯入" icon="square.and.arrow.down"
      message={jira.configured ? `組織已連到 ${jira.baseURL}。` : "組織還沒設定 Jira,請洽組織管理員。"} />;
  }
  const ready = jira.configured && jira.loggedIn && !jira.error;
  return (
    <div className="page-scroll">
      <div className="page-inner">
        <div className={"col gap12 " + css.wrap}>
          <div className="row gap8">
            <SIcon name="square.and.arrow.down" size={16} />
            <span className="h3">從 Jira 匯入 Issue</span>
          </div>
          {ready && !editing ? (
            <>
              <div className="row gap8 caption muted">
                <span>已連線 {jira.baseURL}{jira.account ? `(${jira.account})` : ""}</span>
                <button className="btn link" onClick={() => setEditing(true)}>更換連線</button>
              </div>
              <ProjectPicker />
            </>
          ) : (
            <SetupForm jira={jira} onSaved={() => setEditing(false)} onCancel={ready ? () => setEditing(false) : undefined} />
          )}
        </div>
      </div>
    </div>
  );
}

function SetupForm({ jira, onSaved, onCancel }: { jira: JiraView; onSaved: () => void; onCancel?: () => void }) {
  const [baseURL, setBaseURL] = useState(jira.baseURL ?? "");
  const [email, setEmail] = useState(jira.email ?? "");
  const [token, setToken] = useState("");
  const { busy, error, run } = useRun();
  const cloud = isCloudURL(baseURL);
  // 網址換了,後端會刪掉舊憑證:一定要重新輸入 token
  const needToken = !jira.loggedIn || !sameBase(baseURL, jira.baseURL ?? "");
  return (
    <div className="col gap8">
      {jira.configured && jira.error && <Banner>{jira.error}</Banner>}
      <label className={fieldClass}><span>Jira 網址(https)</span>
        <input className="input" placeholder="https://your-team.atlassian.net" value={baseURL} onChange={(e) => setBaseURL(e.target.value)} />
      </label>
      <label className={fieldClass}><span>{cloud ? "登入用的 email" : "帳號 email(Jira Cloud 必填;Server / Data Center 用個人存取權杖時留空)"}</span>
        <input className="input" autoComplete="off" placeholder="me@example.com" value={email} onChange={(e) => setEmail(e.target.value)} />
      </label>
      <label className={fieldClass}><span>{email.trim() ? "API token" : "API token / 個人存取權杖"}</span>
        <input className="input" type="password" autoComplete="new-password" value={token} onChange={(e) => setToken(e.target.value)}
          placeholder={jira.loggedIn ? "已設定,輸入新的會取代" : "加密存放在伺服器,不會顯示"} />
      </label>
      <div className="caption muted">
        {cloud
          ? <>Jira Cloud:到 <a href="https://id.atlassian.com/manage-profile/security/api-tokens" target="_blank" rel="noopener">Atlassian 帳號 › 安全性 › API token</a> 建立。</>
          : <>Server / Data Center:在 Jira 的「個人資料 › 個人存取權杖」建立;網址在內網時,請伺服器維運者把主機名稱加進 OMIXOR_JIRA_ALLOWED_HOSTS。</>}
        {" "}只需要讀取權限;omixor 只讀 Jira,不會修改。憑證是整個組織共用的,存好後任何人都讀不回來。
      </div>
      {error && <Banner>{error}</Banner>}
      <div className="row gap8">
        <button className="btn primary" disabled={busy || !baseURL.trim() || (needToken && !token.trim())}
          onClick={() => run(async () => { const t = token; setToken(""); await action("jira_setup", { baseURL, email, token: t }); onSaved(); })}>
          {busy ? "連線中…" : "連線"}
        </button>
        {onCancel && <button className="btn" onClick={onCancel}>取消</button>}
      </div>
    </div>
  );
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

function ProjectPicker() {
  const [projects, setProjects] = useState<Project[]>();
  const [picked, setPicked] = useState<string[]>([]);
  const [query, setQuery] = useState("");
  const [includeClosed, setIncludeClosed] = useState(false);
  const [totals, setTotals] = useState<Totals>();
  const [finished, setFinished] = useState(false);
  const stop = useRef(false);
  const load = useRun();
  const imp = useRun();
  useEffect(() => { void load.run(async () => setProjects(await action<Project[]>("jira_projects"))); }, []); // eslint-disable-line react-hooks/exhaustive-deps

  // 一頁一頁匯入:有下一頁就等閘門的間隔再呼叫;中途失敗保留已匯入的結果(重按會從頭來,已匯入的算略過)
  const start = () => imp.run(async () => {
    stop.current = false;
    setFinished(false);
    let acc = emptyTotals();
    let req: { cursor?: string } | null = {};
    while (req) {
      const r: PageResult = await action<PageResult>("jira_import", { projects: picked, includeClosed, ...req });
      acc = addPage(acc, r);
      setTotals(acc);
      req = nextRequest(r);
      if (req && stop.current) break;
      if (req) await sleep(GAP_MS);
      if (req && stop.current) break;
    }
    setFinished(!stop.current);
  });

  const q = query.trim().toLowerCase();
  const list = (projects ?? []).filter((p) => !q || p.key.toLowerCase().includes(q) || p.name.toLowerCase().includes(q));
  const toggle = (k: string, on: boolean) => setPicked((s) => (on ? [...s, k] : s.filter((x) => x !== k)));
  return (
    <div className="col gap8">
      {load.error && <Banner>{load.error}</Banner>}
      {!projects ? <div className="muted">{load.busy ? "讀取專案中…" : ""}</div> : projects.length === 0 ? (
        <div className="muted">這個帳號看不到任何專案。</div>
      ) : (
        <>
          <input className="input" placeholder={`搜尋專案(共 ${projects.length} 個)`} value={query} onChange={(e) => setQuery(e.target.value)} />
          <div className={"col gap4 " + css.picker}>
            {list.map((p) => (
              <Check key={p.key} on={picked.includes(p.key)} onChange={(v) => toggle(p.key, v)}>
                <span className="mono">{p.key}</span> <span>{p.name}</span>
              </Check>
            ))}
            {list.length === 0 && <div className="caption muted">沒有符合的專案</div>}
          </div>
          <Check on={includeClosed} onChange={setIncludeClosed}>包含已完成的 Issue(匯入後是已關閉)</Check>
          <div className="caption muted">會匯入標題、說明、狀態、優先度、標籤、留言與圖片附件;再匯入一次會更新同一筆,不會重複。專案多或 Issue 多時會分批進行(每批最多 100 筆)。</div>
        </>
      )}
      {totals && <Progress totals={totals} running={imp.busy} finished={finished} />}
      {imp.error && <Banner>{imp.error}</Banner>}
      <div className="row gap8">
        <button className="btn primary" disabled={imp.busy || picked.length === 0} onClick={start}>
          {imp.busy ? "匯入中…" : picked.length ? `匯入 ${picked.length} 個專案` : "選擇要匯入的專案"}
        </button>
        {imp.busy && <button className="btn" onClick={() => { stop.current = true; }}>停止</button>}
      </div>
    </div>
  );
}

function Progress({ totals: t, running, finished }: { totals: Totals; running: boolean; finished: boolean }) {
  return (
    <div className="col gap4">
      <div>
        {finished ? "匯入完成" : running ? "匯入中" : "已停止"}:新增 <b>{t.created}</b> 筆、更新 <b>{t.updated}</b> 筆、略過(沒變)<b>{t.skipped}</b> 筆,
        共 {t.comments} 則留言、{t.images} 張圖片。
      </div>
      <div className="caption muted">已讀 {t.fetched}{t.total !== undefined ? ` / ${t.total}` : ""} 筆(第 {t.pages} 批)</div>
      {t.problems.map((p, i) => <Banner key={i}>{p}</Banner>)}
      {t.warnings.map((w, i) => <div key={i} className="caption muted">{w}</div>)}
    </div>
  );
}

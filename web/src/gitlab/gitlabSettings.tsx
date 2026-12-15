// GitLab 的設定元件(設定 › 程式碼倉庫 用):伺服器網址、追蹤的專案。
// 從原本的 GitLab 分頁搬出來;資料在 開發進度 › Repositories(只看資料)。
// 讀寫在 server/gitlab.ts。
import { useState } from "react";
import { useRun } from "../api";
import { addGitlabProject, refreshGitlab, removeGitlabProject, saveGitlabURL, type GitLabView } from "../server/gitlab";
import { Banner } from "../components/Callout";
import { Card, cardTitleClass } from "../components/Card";
import { SIcon } from "../components/SIcon";
import { useAct } from "../components/Toast";
import { Row, Section } from "../sections/settings/form";
import { HostChangeHint } from "../sections/settings/OrgCredential";
import css from "./gitlab.module.css";

const openURL = (u: string) => u && window.open(u, "_blank", "noopener");
const err = (e: any) => String(e?.message ?? e);

/** 網址是組織的設定;CA 憑證檔與不驗證憑證沒有(核心只信任伺服器設定的 CA) */
export function ServerCard({ gl }: { gl: GitLabView }) {
  const [base, setBase] = useState(gl.baseURL ?? "");
  const { busy, error, run } = useRun();
  return (
    <Card>
      <div className={cardTitleClass}>1. 公司的 GitLab 在哪裡</div>
      <input className="input" placeholder="https://gitlab.corp.example.com" value={base} onChange={(e) => setBase(e.target.value)} />
      <div className="caption muted">只要網址(不用 /api/v4)。omixor 只讀,token 只會送到這一台主機。</div>
      <HostChangeHint what="手動貼的權杖(PAT)" />
      <button className={"btn primary " + css.selfStart} disabled={busy || !base.trim()} onClick={() => run(() => saveGitlabURL(base.trim()))}>儲存</button>
      {error && <Banner>{error}</Banner>}
    </Card>
  );
}

/** 追蹤的專案:清單(在 GitLab 打開、停止追蹤)與新增。專案清單是組織的設定。 */
export function GitLabProjects({ gl }: { gl: GitLabView }) {
  const [newProject, setNewProject] = useState("");
  const [projectError, setProjectError] = useState<string>();
  const { run, toastEl } = useAct();
  const projects = gl.settings?.projects ?? [];
  const editable = gl.canEdit !== false; // 只有組織管理員能改組織設定
  const snapProjects = gl.snapshot?.projects ?? [];
  const nameOf = (key: string) => snapProjects.find((p) => p.key === key)?.path ?? key;
  const webOf = (key: string) => snapProjects.find((p) => p.key === key)?.url ?? `${gl.baseURL}/${key}`;
  const addProject = async () => {
    try {
      await addGitlabProject(newProject.trim());
      setNewProject(""); setProjectError(undefined);
      refreshGitlab().catch(() => undefined);
    } catch (e) { setProjectError(err(e)); }
  };
  return (
    <Section header="追蹤的專案" icon="shippingbox" footer="可以有子群組,也可以貼專案網址或數字 id。追蹤的專案是組織的設定,組織內的人都會看到,只有組織管理員能改。">
      {projects.length === 0 && <Row><span className="muted">還沒追蹤任何專案</span></Row>}
      {projects.map((k) => (
        <Row key={k}>
          <SIcon name="shippingbox" size={13} className="muted" />
          <span className="grow ellipsis">{nameOf(k)}</span>
          <button className="btn small link" onClick={() => openURL(webOf(k))}>在 GitLab 打開</button>
          {editable && <button className="btn small danger" onClick={() => run(() => removeGitlabProject(k))}>停止追蹤</button>}
        </Row>
      ))}
      {editable && <Row>
        <input className="input grow" placeholder="group/project 或 id" value={newProject} onChange={(e) => setNewProject(e.target.value)} onKeyDown={(e) => e.key === "Enter" && !e.nativeEvent.isComposing && newProject.trim() && addProject()} />
        <button className="btn" disabled={!newProject.trim()} onClick={addProject}>加入</button>
      </Row>}
      {projectError && <Row><span className={"caption c-red"}>{projectError}</span></Row>}
      {!projectError && gl.settingsError && <Row><span className={"caption c-warn"}>組織設定:{gl.settingsError}</span></Row>}
      {toastEl}
    </Section>
  );
}

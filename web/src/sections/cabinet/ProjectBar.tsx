// 文件櫃的專案切換:未分專案(原本的組織文件櫃)+ 組織的各專案(PRJ-<n>)。專案預設組織成員都看得到,受限專案只有
// 專案成員與組織管理員看得到(開關在新增 / 修改專案的視窗)。
// 新增、改名、改受限、刪除專案要組織管理員(核心檢查;裡面還有文件時刪不掉,顯示伺服器的錯誤訊息)。成員與倉庫連結在 ProjectAccess.tsx
import { useState, type ReactNode } from "react";
import { useQuery, useRun } from "../../api";
import { useIsOrgAdmin } from "../development/issueApi";
import { issuesQuery } from "../../server/issues";
import { createProject, deleteProject, updateProject } from "../../server/projects";
import { AutoTextarea } from "../../components/AutoTextarea";
import { ErrorText } from "../../components/ErrorText";
import { Icon } from "../../components/Icon";
import { iconButtonClass } from "../../components/IconButton";
import { MenuButton } from "../../components/Menu";
import { Modal } from "../../components/Modal";
import { Switch } from "../../components/Switch";
import type { Project } from "../../models";
import { cleanProjectKey, projectHasIssues, projectKeyProblem } from "../development/issueModel";
import s from "./cabinet.module.css";
import { ProjectMembersSheet, ProjectReposSheet } from "./ProjectAccess";

/** 專案的顯示名稱:未分專案 / 名稱(找不到時顯示 id) */
export const projectLabel = (id: string | undefined, projects: Project[]) =>
  !id ? "未分專案" : projects.find((p) => p.id === id)?.name ?? id;

export function ProjectBar({ project, projects, projectsError, onChange, trailing }: { project: string; projects: Project[]; projectsError?: string; onChange: (id: string) => void; trailing?: ReactNode }) {
  const [editing, setEditing] = useState<Project | "new">();
  const [deleting, setDeleting] = useState<Project>();
  const [access, setAccess] = useState<"members" | "repos">();
  const cur = projects.find((p) => p.id === project);
  return (
    <div className={"col gap4 " + s.projectBar}>
      <div className="row gap6">
        <Icon name="square.stack.3d.up" size={13} className="muted" />
        <select className={"select grow " + s.projectSelect} value={project} title={cur?.description || undefined} onChange={(e) => onChange(e.target.value)}>
          <option value="">未分專案</option>
          {projects.map((p) => <option key={p.id} value={p.id}>{p.name}{p.key ? ` (${p.key})` : ""}{p.restricted ? " · 受限" : ""}</option>)}
          {project && !cur && <option value={project}>{project}</option>}
        </select>
        <MenuButton className={iconButtonClass.normal} title="專案" align="right" label={<Icon name="ellipsis.circle" size={14} />} items={[
          { label: "新增專案…", onClick: () => setEditing("new") },
          { label: "改名或說明…", disabled: !cur, onClick: () => cur && setEditing(cur) },
          { label: "成員…", disabled: !cur, onClick: () => setAccess("members") },
          { label: "連結的倉庫…", disabled: !cur, onClick: () => setAccess("repos") },
          "sep",
          { label: "刪除專案…", danger: true, disabled: !cur, onClick: () => cur && setDeleting(cur) },
        ]} />
        {trailing}
      </div>
      {cur?.description && <span className="caption muted ellipsis" title={cur.description}>{cur.description}</span>}
      {projectsError && <span className={"caption " + s.orange} title={projectsError}>讀不到專案清單:{projectsError}</span>}
      {editing && <ProjectSheet project={editing === "new" ? undefined : editing} onClose={() => setEditing(undefined)} onSaved={(p) => onChange(p.id)} />}
      {deleting && <DeleteProjectSheet project={deleting} onClose={() => setDeleting(undefined)} onDeleted={() => onChange("")} />}
      {cur && access === "members" && <ProjectMembersSheet key={cur.id} project={cur} onClose={() => setAccess(undefined)} />}
      {cur && access === "repos" && <ProjectReposSheet key={cur.id} project={cur} onClose={() => setAccess(undefined)} />}
    </div>
  );
}

/** 新增或修改專案(名稱必填、組織內不重複,由伺服器檢查) */
function ProjectSheet({ project, onClose, onSaved }: { project?: Project; onClose: () => void; onSaved: (p: Project) => void }) {
  const [name, setName] = useState(project?.name ?? "");
  const [description, setDescription] = useState(project?.description ?? "");
  const [key, setKey] = useState(project?.key ?? "");
  const { data: issues } = useQuery(issuesQuery);
  const [restricted, setRestricted] = useState(project?.restricted ?? false);
  // 受限旗標只有組織管理員能改(專案管理員不行);只決定顯示,權限由核心判斷
  const isAdmin = useIsOrgAdmin();
  const restrictedChanged = restricted !== (project?.restricted ?? false);
  // 專案已經有 Issue 時代號不能改(伺服器連垃圾桶裡的也算;畫面只看得到清單裡的,提早唯讀,最後以伺服器回的訊息為準)
  const keyLocked = !!project && !!project.key && projectHasIssues(project.id, Array.isArray(issues) ? issues : []);
  const keyProblem = projectKeyProblem(key);
  const { busy, error, run } = useRun();
  const save = () => run(async () => {
    const k = cleanProjectKey(key);
    const access = restrictedChanged ? { restricted } : {}; // 沒改就不送
    const p = project
      ? await updateProject(project.id, { name: name.trim(), description: description.trim(), ...(!keyLocked && k !== (project.key ?? "") ? { key: k } : {}), ...access })
      : await createProject({ name: name.trim(), description: description.trim(), ...(k ? { key: k } : {}), ...access });
    if (p?.id) onSaved(p);
    onClose();
  });
  return (
    <Modal open onClose={onClose} width={460} title={project ? `專案 ${project.id}` : "新增專案"}>
      <span className="caption muted">專案有自己的文件櫃;Issue 可以放進有代號的專案,頻道、角色仍屬於組織。</span>
      <input className="input" autoFocus placeholder="專案名稱" value={name} onChange={(e) => setName(e.target.value)}
        onKeyDown={(e) => { if (e.key === "Enter" && name.trim() && !busy) save(); }} />
      <div className="col gap4">
        <input className="input mono" placeholder="代號(例如 APP;2 到 10 個大寫英數字)" value={key} disabled={keyLocked} maxLength={10}
          onChange={(e) => setKey(e.target.value.toUpperCase())} />
        {keyLocked
          ? <span className="caption muted">這個專案已經有 Issue,代號不能再改(Issue 的編號是 {project?.key}-<i>n</i>)。</span>
          : keyProblem ? <span className={"caption c-red"}>{keyProblem}</span>
          : <span className="caption muted">專案裡 Issue 的編號是「代號-流水號」,例如 {cleanProjectKey(key) || "APP"}-1;沒有代號的專案不能放 Issue。組織內不能重複,有 Issue 之後就不能改。</span>}
      </div>
      <AutoTextarea minRows={3} maxRows={8} placeholder="說明(選填)" value={description} onChange={setDescription} />
      <div className="row gap8">
        <Switch on={restricted} disabled={!isAdmin || busy} title="受限專案" onChange={setRestricted} />
        <span>受限專案</span>
      </div>
      <span className="caption muted">
        {restricted ? "只有專案成員和組織管理員看得到這個專案、它的 Issue 與文件。" : "組織成員都看得到這個專案、它的 Issue 與文件。"}
        {!isAdmin && "只有組織管理員可以改。"}
      </span>
      {project && restrictedChanged && (
        <span className="caption c-red">
          {restricted
            ? "儲存後,不是專案成員的人立刻看不到;非成員角色排給這個專案 Issue、還沒領取的任務會取消。請先確認成員名單。"
            : "儲存後,組織裡的每個成員都看得到原本受限的 Issue 與文件。"}
        </span>
      )}
      <ErrorText>{error}</ErrorText>
      <div className={"row gap8 " + s.end}>
        <button className="btn" onClick={onClose}>取消</button>
        <button className="btn primary" disabled={!name.trim() || busy || !!keyProblem} onClick={save}>{project ? "儲存" : "建立"}</button>
      </div>
    </Modal>
  );
}

/** 刪除專案:裡面還有文件或 Issue(含垃圾桶裡的)時伺服器會拒絕,錯誤訊息照伺服器的顯示 */
function DeleteProjectSheet({ project, onClose, onDeleted }: { project: Project; onClose: () => void; onDeleted: () => void }) {
  const { busy, error, run } = useRun();
  const del = () => run(async () => { await deleteProject(project.id); onDeleted(); onClose(); });
  return (
    <Modal open onClose={onClose} width={420} title={`刪除專案「${project.name}」?`}>
      <span className="muted">專案的文件櫃結構會一起刪除。裡面還有文件或 Issue(包含垃圾桶裡的)時不能刪,請先把文件、Issue 搬到別的專案或刪除;垃圾桶裡的 Issue 要由組織管理員永久刪除。</span>
      <ErrorText>{error}</ErrorText>
      <div className={"row gap8 " + s.end}>
        <button className="btn" onClick={onClose}>取消</button>
        <button className="btn red" disabled={busy} onClick={del}>刪除</button>
      </div>
    </Modal>
  );
}

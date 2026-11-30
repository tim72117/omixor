// 專案的成員與倉庫連結(從 ProjectBar 的選單打開)。能不能改只決定顯示,權限由核心判斷:
// 成員的增刪改要組織管理員或專案管理員(project.myRole 是 admin);倉庫連結要組織管理員。
import { useState } from "react";
import { action, useActionQuery, useRun, useView } from "../../api";
import { ErrorText } from "../../components/ErrorText";
import { Icon } from "../../components/Icon";
import { iconButtonClass } from "../../components/IconButton";
import { Modal } from "../../components/Modal";
import { Pill } from "../../components/Pill";
import { useDirectory } from "../../lib/directory";
import type { Project, ProjectMember } from "../../models";
import s from "./cabinet.module.css";

const ROLES = [{ id: "member", label: "成員" }, { id: "admin", label: "專案管理員" }];
const roleLabel = (id: string) => ROLES.find((r) => r.id === id)?.label ?? id;

export function ProjectMembersSheet({ project, onClose }: { project: Project; onClose: () => void }) {
  const [members, loadError, reload] = useActionQuery<ProjectMember[]>("project_members", { id: project.id }, ["projects"]);
  const dir = useDirectory();
  const [actor, setActor] = useState("");
  const [role, setRole] = useState("member");
  const { busy, error, run } = useRun();
  const canEdit = project.myRole === "admin";
  const apply = (f: () => Promise<unknown>) => run(async () => { await f(); reload(); });
  const save = (who: string, r: string) => apply(() => action("project_member_set", { id: project.id, actor: who, role: r }));
  const taken = new Set((members ?? []).map((m) => m.node));
  const candidates = [
    ...dir.people.map((p) => ({ node: "user:" + p.id, label: p.name === p.id ? p.id : `${p.name}(${p.id})` })),
    ...dir.agents.map((a) => ({ node: "agent:" + a.id, label: `${a.name}(角色)` })),
  ].filter((c) => !taken.has(c.node));

  return (
    <Modal open onClose={onClose} width={520} title={`「${project.name}」的成員`}>
      <span className="caption muted">
        {project.restricted ? "受限專案:只有下列成員和組織管理員看得到。" : "這個專案組織成員都看得到;成員名單在專案設為受限時決定誰看得到。"}
      </span>
      {!members && !loadError && <span className="muted">載入中…</span>}
      {members?.length === 0 && <span className="muted">還沒有專案成員</span>}
      {members?.map((m) => (
        <div key={m.node} className="row gap8">
          <Icon name={m.node.startsWith("agent:") ? "sparkles" : "person.crop.circle"} size={16} />
          <span className="grow ellipsis" title={m.actor?.email}>{m.actor?.name ?? m.node}</span>
          {canEdit ? (
            <>
              <select className="select" disabled={busy} value={m.role} onChange={(e) => void save(m.node, e.target.value)}>
                {ROLES.map((r) => <option key={r.id} value={r.id}>{r.label}</option>)}
              </select>
              <button className={iconButtonClass.normal} title="移除" disabled={busy} onClick={() => void apply(() => action("project_member_remove", { id: project.id, actor: m.node }))}><Icon name="trash" size={14} /></button>
            </>
          ) : <Pill text={roleLabel(m.role)} />}
        </div>
      ))}
      {canEdit && (
        <div className="row gap8">
          <select className="select grow" value={actor} disabled={busy} onChange={(e) => setActor(e.target.value)}>
            <option value="">選擇要加入的人或角色</option>
            {candidates.map((c) => <option key={c.node} value={c.node}>{c.label}</option>)}
          </select>
          <select className="select" value={role} disabled={busy} onChange={(e) => setRole(e.target.value)}>
            {ROLES.map((r) => <option key={r.id} value={r.id}>{r.label}</option>)}
          </select>
          <button className="btn" disabled={busy || !actor} onClick={() => { void save(actor, role); setActor(""); }}>加入</button>
        </div>
      )}
      <ErrorText>{error || loadError}</ErrorText>
      <div className={"row gap8 " + s.end}>
        <button className="btn" onClick={onClose}>關閉</button>
      </div>
    </Modal>
  );
}

export function ProjectReposSheet({ project, onClose }: { project: Project; onClose: () => void }) {
  const [org] = useView<{ canEdit: boolean }>("members", ["members", "orgs"]);
  const [repo, setRepo] = useState("");
  const { busy, error, run } = useRun();
  const canEdit = !!org?.canEdit;
  const link = () => repo.trim() && run(async () => { await action("project_repo_link", { id: project.id, repo: repo.trim() }); setRepo(""); });
  return (
    <Modal open onClose={onClose} width={480} title={`「${project.name}」連結的倉庫`}>
      <span className="caption muted">連結只用在預設值與篩選,不影響權限:建立 Issue 沒指定專案、倉庫只連到一個專案時預設放進那個專案。</span>
      {project.repos.length === 0 && <span className="muted">還沒有連結倉庫</span>}
      {project.repos.map((r) => (
        <div key={r} className="row gap8">
          <Icon name="chevron.left.forwardslash.chevron.right" size={14} />
          <span className="grow mono ellipsis">{r}</span>
          {canEdit && <button className={iconButtonClass.normal} title="取消連結" disabled={busy} onClick={() => void run(() => action("project_repo_unlink", { id: project.id, repo: r }))}><Icon name="trash" size={14} /></button>}
        </div>
      ))}
      {canEdit ? (
        <div className="row gap8">
          <input className="input mono grow" placeholder="owner/name 或 gitlab:group/name" value={repo} disabled={busy}
            onChange={(e) => setRepo(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter" && !e.nativeEvent.isComposing) void link(); }} />
          <button className="btn" disabled={busy || !repo.trim()} onClick={() => void link()}>連結</button>
        </div>
      ) : <span className="caption muted">只有組織管理員可以連結或取消連結。</span>}
      <ErrorText>{error}</ErrorText>
      <div className={"row gap8 " + s.end}>
        <button className="btn" onClick={onClose}>關閉</button>
      </div>
    </Modal>
  );
}

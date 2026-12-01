// 設定 › 組織成員:接 omixor 核心的成員(角色 admin / member)
import { useState } from "react";
import { useQuery, useRun } from "../../api";
import { membersQuery, removeMember, saveMember, type Member } from "../../server/members";
import { Icon } from "../../components/Icon";
import { iconButtonClass } from "../../components/IconButton";
import { Pill } from "../../components/Pill";
import { Row, Section } from "./form";
import css from "./settings.module.css";

const ROLES = [{ id: "admin", label: "管理員" }, { id: "member", label: "成員" }];

export function SettingsMembers() {
  const { data: v, reload } = useQuery(membersQuery, { topics: ["orgs"] });
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("member");
  const { busy, error: err, run } = useRun();
  const apply = (f: () => Promise<unknown>) => run(async () => { await f(); reload(); });
  if (!v) return <Section header="組織成員"><Row><span className="muted">載入中…</span></Row></Section>;
  const members = v.members ?? [];
  const canEdit = v.canEdit;
  const add = () => email.trim() && apply(async () => { await saveMember(email.trim(), role); setEmail(""); });
  const remove = (m: Member) => {
    if (!window.confirm(`把 ${m.email} 從這個組織移除?`)) return;
    apply(() => removeMember(m.email));
  };
  return (
    <Section header={`組織成員(${members.length})`}
      footer="管理員可以新增、移除成員與改角色;成員只能存取組織的內容。新增的 email 要已經是這台伺服器的使用者(請對方先登入一次,或請伺服器管理員先建立)。">
      {v.error && <Row><span className={"row gap6 " + css.danger}><Icon name="exclamationmark.triangle" size={13} />{v.error}</span></Row>}
      {!v.error && members.length === 0 && <Row><span className="muted">尚未加入任何成員</span></Row>}
      {members.map((m) => (
        <Row key={m.email}>
          <Icon name="person.crop.circle" size={22} />
          <div className="col grow">
            <span className={"fw-medium"}>{m.name || m.email}</span>
            <span className="caption muted">{m.name ? m.email : ""}</span>
          </div>
          {canEdit ? (
            <>
              <select className={"select " + css.minW100} disabled={busy} value={m.role} onChange={(e) => apply(() => saveMember(m.email, e.target.value))}>
                {ROLES.map((r) => <option key={r.id} value={r.id}>{r.label}</option>)}
              </select>
              <button className={iconButtonClass.normal} title="移除" disabled={busy} onClick={() => remove(m)}><Icon name="trash" size={14} /></button>
            </>
          ) : <Pill text={ROLES.find((r) => r.id === m.role)?.label ?? m.role} color={m.role === "admin" ? "var(--accent)" : "secondary"} />}
        </Row>
      ))}
      {canEdit && !v.error && (
        <Row>
          <input className="input grow" type="email" placeholder="新成員的 email" value={email} disabled={busy} onChange={(e) => setEmail(e.target.value)} onKeyDown={(e) => e.key === "Enter" && !e.nativeEvent.isComposing && add()} />
          <select className={"select " + css.minW100} value={role} onChange={(e) => setRole(e.target.value)}>
            {ROLES.map((r) => <option key={r.id} value={r.id}>{r.label}</option>)}
          </select>
          <button className="btn" disabled={busy || !email.trim()} onClick={add}>新增</button>
        </Row>
      )}
      {err && <Row><span className={css.danger}>{err}</span></Row>}
    </Section>
  );
}

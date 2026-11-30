// 設定 › 帳號:這台伺服器的使用者(只有伺服器管理員看得到這頁):停用(連同撤銷全部登入與授權)/ 啟用、撤銷 MCP(OAuth)授權。
// 新增帳號、改伺服器角色不在畫面上(用 omixor CLI)。
import { useState } from "react";
import { action, useRun, useView } from "../../api";
import { useAuth } from "../../auth/auth";
import { useConfirm } from "../../components/Confirm";
import { ErrorText } from "../../components/ErrorText";
import { Icon } from "../../components/Icon";
import { Pill } from "../../components/Pill";
import { dateTime } from "../../lib/format";
import { Form, Row, Section } from "./form";

type ServerUser = { id: string; email: string; name: string; role: string; disabled: boolean; lastLoginAt?: string };

export function SettingsUsers() {
  const [users, loadError, reload] = useView<ServerUser[]>("admin_users");
  const me = useAuth()?.user?.id;
  const { busy, error, run } = useRun();
  const [notice, setNotice] = useState("");
  const [dialog, confirm] = useConfirm();
  const apply = (f: () => Promise<string>) => run(async () => { setNotice(""); setNotice(await f()); reload(); });

  const setDisabled = (u: ServerUser, disabled: boolean) => apply(async () => {
    await action("user_set_disabled", { email: u.email, disabled });
    return disabled ? `已停用 ${u.email}` : `已啟用 ${u.email}`;
  });
  const askDisable = (u: ServerUser) => confirm({
    title: `停用 ${u.email}?`,
    message: "停用期間這個人不能登入。CLI、App、瀏覽器的登入與 MCP 授權全部撤銷,重新啟用也不會復原,要重新登入、重新授權。",
    buttons: [{ label: "停用", danger: true, onClick: () => void setDisabled(u, true) }],
  });
  const askRevoke = (u: ServerUser) => confirm({
    title: `撤銷 ${u.email} 的 MCP 授權?`,
    message: "這個人授權過的 MCP 用戶端(例如 Claude)全部要重新授權;帳號本身不受影響。",
    buttons: [{
      label: "撤銷授權", danger: true,
      onClick: () => void apply(async () => {
        const r = await action<{ revoked?: number }>("user_oauth_revoke", { email: u.email });
        return r?.revoked ? `已撤銷 ${u.email} 的 MCP 授權` : `${u.email} 沒有可以撤銷的 MCP 授權`;
      }),
    }],
  });

  return (
    <Form>
      <Section header={`使用者(${users?.length ?? 0})`} icon="person.2" footer="這裡管的是整台伺服器的帳號(組織裡的成員與角色在 設定 › 成員);停用、啟用、撤銷授權都會寫進稽核紀錄。">
        {!users && !loadError && <Row><span className="muted">載入中…</span></Row>}
        {users?.map((u) => (
          <Row key={u.id}>
            <Icon name="person.crop.circle" size={22} />
            <div className="col grow">
              <span className="row gap6"><span className="fw-medium">{u.name || u.email}</span>
                {u.role === "admin" && <Pill text="伺服器管理員" color="var(--accent)" />}
                {u.disabled && <Pill text="已停用" color="red" />}
              </span>
              <span className="caption muted">{u.email}{u.lastLoginAt ? ` · 上次登入 ${dateTime(u.lastLoginAt)}` : ""}</span>
            </div>
            <button className="btn small" disabled={busy} onClick={() => askRevoke(u)}>撤銷 MCP 授權</button>
            {u.disabled
              ? <button className="btn small" disabled={busy} onClick={() => void setDisabled(u, false)}>啟用</button>
              : <button className="btn small danger" disabled={busy || u.id === me} title={u.id === me ? "不能停用自己" : undefined} onClick={() => askDisable(u)}>停用</button>}
          </Row>
        ))}
        {notice && <Row><span className="caption muted">{notice}</span></Row>}
        {(error || loadError) && <Row><ErrorText>{error || loadError}</ErrorText></Row>}
      </Section>
      {dialog}
    </Form>
  );
}

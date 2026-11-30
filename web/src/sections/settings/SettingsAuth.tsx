// 設定 › 認證:這台伺服器開了哪些登入方式(只有伺服器管理員看得到這頁)、LDAP 連線測試,以及 LDAP 登入設定(SettingsLdap.tsx)。
// evoleap、GitLab 來自啟動時的環境變數;回應不含任何密碼或金鑰(core/service/auth_status.go)。
import { useState } from "react";
import { action, useRun, useView } from "../../api";
import { ErrorText } from "../../components/ErrorText";
import { Pill } from "../../components/Pill";
import type { AuthCheck, AuthStatusView } from "../../server/admin";
import { Form, Row, Section } from "./form";
import { SettingsLdap } from "./SettingsLdap";

const ENCRYPTION: Record<string, { text: string; color: string }> = {
  ldaps: { text: "LDAPS", color: "green" },
  starttls: { text: "StartTLS", color: "green" },
  none: { text: "明文(密碼未加密)", color: "red" },
};

const on = (enabled: boolean) => (enabled ? <Pill text="已啟用" color="green" /> : <Pill text="未啟用" />);

export function SettingsAuth() {
  const [status, loadError] = useView<AuthStatusView>("admin_auth");
  const { busy, error, run } = useRun();
  const [check, setCheck] = useState<AuthCheck>();
  const ldap = status?.ldap;
  const test = () => run(async () => { setCheck(undefined); setCheck(await action<AuthCheck>("auth_ldap_test", {})); });

  if (!status) {
    return <Form><Section header="認證" icon="key.horizontal">
      <Row>{loadError ? <ErrorText>{loadError}</ErrorText> : <span className="muted">載入中…</span>}</Row>
    </Section></Form>;
  }
  return (
    <Form>
      <Section header="登入方式" icon="key.horizontal" footer="evoleap、GitLab 由伺服器啟動時的環境變數決定(見 docs/configuration.md);LDAP 可以在下面設定,除非已由環境變數指定。">
        <Row label="evoleap">{status.evoleap && <span className="caption muted mono">{status.evoleap.server}</span>}{on(!!status.evoleap)}</Row>
        <Row label="LDAP">{ldap && <span className="caption muted mono">{ldap.server}</span>}{on(!!ldap)}</Row>
        <Row label="GitLab" sub="只用在 CLI、App 與 MCP 授權">{status.gitlab && <span className="caption muted mono">{status.gitlab.server}</span>}{on(!!status.gitlab)}</Row>
      </Section>
      {ldap && (
        <Section header="LDAP" icon="person.badge.key">
          <Row label="連線加密">
            <Pill text={ENCRYPTION[ldap.encryption]?.text ?? ldap.encryption} color={ENCRYPTION[ldap.encryption]?.color} />
            {ldap.encryption !== "none" && !ldap.verifyCert && <Pill text="不驗證伺服器憑證" color="red" />}
          </Row>
          <Row label="找使用者的方式"><span className="muted">{ldap.serviceAccount ? "服務帳號搜尋" : "直接用使用者身分 bind"}</span></Row>
          <Row label="限制群組"><span className="muted">{ldap.requiredGroup ? "只允許指定群組" : "不限制"}</span></Row>
          <Row label="伺服器管理員帳號" sub="登入時升為伺服器管理員;從名單拿掉不會自動降級">
            <span className="muted">{ldap.admins.length ? ldap.admins.join("、") : "沒有設定"}</span>
          </Row>
          <Row label="Email 網域" sub="目錄沒有 mail 時用 帳號@網域"><span className="muted">{ldap.emailDomain || "沒有設定"}</span></Row>
          <Row label="信任目錄的 mail"><span className="muted">{ldap.trustMail ? "是(會對上預先加入的名單)" : "否"}</span></Row>
          <Row label="停用同步" sub="目錄停用帳號之後,已登入的瀏覽器與 MCP 授權何時失效">
            <span className="muted">{ldap.recheck ? "約 10 分鐘內" : "查不了目錄,最長 12 小時"}</span>
          </Row>
          <Row label="連線測試" sub="用目前生效的設定連一次,不需要任何人的帳號密碼">
            <button className="btn small" disabled={busy} onClick={test}>{busy ? "測試中…" : "測試連線"}</button>
          </Row>
          {check && <Row><Pill text={check.ok ? "成功" : "失敗"} color={check.ok ? "green" : "red"} /><span className="caption grow">{check.message}</span></Row>}
          {error && <Row><ErrorText>{error}</ErrorText></Row>}
        </Section>
      )}
      <SettingsLdap />
    </Form>
  );
}

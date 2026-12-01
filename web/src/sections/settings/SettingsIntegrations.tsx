// 設定 › 整合:內建 MCP 伺服器的位址(Swift 的 SettingsIntegrationsPane)。
// 外部服務的整合清單是範例資料,在 samples/settings/IntegrationsList.tsx。
import { Icon } from "../../components/Icon";
import { copyText } from "../../lib/clipboard";
import { Form, Row, Section } from "./form";
import css from "./settings.module.css";
import { StatusDot } from "../../components/StatusDot";

export function SettingsIntegrations() {
  return (
    <Form>
      <McpSection />
    </Form>
  );
}

function McpSection() {
  // MCP 入口和畫面同一台伺服器
  const url = window.location.origin + "/mcp";
  const cmd = `claude mcp add --transport http omixor ${url}`;
  return (
    <Section header="MCP 伺服器">
      <Row>
        <Icon name="point.3.connected.trianglepath.dotted" size={22} color="var(--accent)" />
        <div className="col grow">
          <span className="row gap6"><StatusDot c="green" /><span className={css.strong}>執行中</span></span>
          <span className="caption muted">MCP 用戶端用 OAuth 登入(第一次在瀏覽器授權,預設唯讀);授權頁用這台伺服器啟用的登入方式(例如 LDAP、GitLab、evoleap)。</span>
        </div>
      </Row>
      <Row label="位址"><span className={"mono " + css.selectable}>{url}</span></Row>
      <Row label="加到 Claude Code">
        <span className={"mono caption ellipsis " + css.cmd}>{cmd}</span>
        <button className="btn small" onClick={() => copyText(cmd)}>複製</button>
      </Row>
    </Section>
  );
}

// 設定 › 整合:內建 MCP 伺服器的狀態與位址(Swift 的 SettingsIntegrationsPane)。
// 外部服務的整合清單是範例資料,在 samples/settings/IntegrationsList.tsx。
import { useView } from "../../api";
import { Icon } from "../../components/Icon";
import { copyText } from "../../lib/clipboard";
import { Form, Row, Section } from "./form";
import css from "./settings.module.css";
import { StatusDot } from "../../components/StatusDot";

type Mcp = { status: { state: string; error?: string; local?: boolean; requests: number; lastClient?: string; lastTool?: string; lastRequestAt?: string }; url: string };

export function SettingsIntegrations() {
  return (
    <Form>
      <McpSection />
    </Form>
  );
}

function McpSection() {
  const [m] = useView<Mcp>("mcp");
  const cmd = `claude mcp add --transport http omixor ${m?.url ?? ""}`;
  const st = m?.status;
  const [text, tone] = !st ? ["…", "gray"]
    : st.state === "listening" ? [st.local ? "執行中(只限這台電腦)" : "執行中", "green"]
    : [st.error ?? "沒有 MCP 入口", "orange"];
  return (
    <Section header="MCP 伺服器">
      <Row>
        <Icon name="point.3.connected.trianglepath.dotted" size={22} color="var(--accent)" />
        <div className="col grow">
          <span className="row gap6"><StatusDot c={tone} /><span className={css.strong}>{text}</span></span>
          <span className="caption muted">MCP 用戶端用 OAuth 登入(第一次在瀏覽器授權,預設唯讀);授權頁用這台伺服器啟用的登入方式(例如 LDAP、GitLab、evoleap)。</span>
        </div>
      </Row>
      {m?.url && (
        <>
          <Row label="位址"><span className={"mono " + css.selectable}>{m.url}</span></Row>
          <Row label="加到 Claude Code">
            <span className={"mono caption ellipsis " + css.cmd}>{cmd}</span>
            <button className="btn small" onClick={() => copyText(cmd)}>複製</button>
          </Row>
        </>
      )}
      {st && st.requests > 0 && (
        <Row label="最近使用">
          <span className="muted">{[st.lastClient, st.lastTool, st.lastRequestAt && new Date(st.lastRequestAt).toLocaleTimeString("zh-TW", { hour12: false })].filter(Boolean).join(" · ")} · 共 {st.requests} 次請求</span>
        </Row>
      )}
    </Section>
  );
}

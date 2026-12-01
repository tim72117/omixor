// 設定 › 整合的外部服務清單:依類別列出、連線 / 中斷連線(view integrations、action integration_set,範例資料)。
// 原本在 sections/settings/SettingsIntegrations.tsx;children 放在摘要和清單之間(原本是 MCP 伺服器區塊)。復原方式見 ../README.md。
import { useState, type ReactNode } from "react";
import { useRun } from "../../api";
import { action, useView } from "../sampleStubs";
import { EmptyState } from "../../components/EmptyState";
import { ErrorText } from "../../components/ErrorText";
import { Icon } from "../../components/Icon";
import { Modal } from "../../components/Modal";
import { Spinner } from "../../components/Spinner";
import { arr, type Integration } from "../../models";
import { Form, Row, Section } from "../../sections/settings/form";
import css from "../../sections/settings/settings.module.css";

export function IntegrationsList({ children }: { children?: ReactNode }) {
  const [raw, err] = useView<Integration[]>("integrations");
  const [query, setQuery] = useState("");
  const [onlyConnected, setOnlyConnected] = useState(false);
  const [connecting, setConnecting] = useState<Set<string>>(new Set());
  const [pending, setPending] = useState<Integration>();
  const { error, run } = useRun();
  const all = arr<Integration>(raw);
  const q = query.trim().toLowerCase();
  const filtered = all.filter((i) => (!onlyConnected || i.connected) && (!q || [i.name, i.category, i.detail].some((s) => s.toLowerCase().includes(q))));
  const cats = [...new Set(filtered.map((i) => i.category))].sort();
  /** 模擬 OAuth/驗證往返後完成連線 */
  const connect = (i: Integration) => {
    setConnecting((s) => new Set([...s, i.id]));
    window.setTimeout(() => {
      run(() => action("integration_set", { id: i.id, connected: true })).finally(() => setConnecting((s) => { const n = new Set(s); n.delete(i.id); return n; }));
    }, 900);
  };
  return (
    <Form>
      <Section>
        <Row>
          <Icon name="puzzlepiece.extension.fill" size={22} color="var(--accent)" />
          <div className="col grow">
            <span className={css.strong}>已連線 {all.filter((i) => i.connected).length} / {all.length} 個整合</span>
            <span className="caption muted">omixor 透過這些整合讀取原始碼、CI/CD、雲端資源與監控資料,並送出通知。</span>
          </div>
        </Row>
        <Row>
          <input className="input grow" placeholder="搜尋整合" value={query} onChange={(e) => setQuery(e.target.value)} />
          <label className="row gap4"><input type="checkbox" checked={onlyConnected} onChange={(e) => setOnlyConnected(e.target.checked)} />只顯示已連線</label>
        </Row>
      </Section>
      {children}
      <ErrorText>{error ?? err}</ErrorText>
      {raw === undefined && !err ? <div className="muted">載入中…</div> : all.length === 0 ? (
        <Section><EmptyState title="尚無可用的整合" icon="puzzlepiece.extension" message="整合清單載入後會顯示在這裡。" /></Section>
      ) : filtered.length === 0 ? (
        <Section><Row><span className="muted">找不到符合「{query}」的整合</span></Row></Section>
      ) : cats.map((c) => (
        <Section key={c} header={c}>
          {filtered.filter((i) => i.category === c).map((i) => (
            <Row key={i.id}>
              <span className={css.intIcon + (i.connected ? " " + css.on : "")}>
                <Icon name={i.icon} size={15} color={i.connected ? "var(--accent)" : "var(--fg2)"} />
              </span>
              <div className="col grow"><span className={"fw-medium"}>{i.name}</span><span className="caption muted">{i.detail}</span></div>
              {connecting.has(i.id) ? <><Spinner size={12} /><span className="caption muted">連線中…</span></>
                : i.connected ? (
                  <>
                    <span className={"row gap4 caption " + css.good}><Icon name="checkmark.circle.fill" size={12} />已連線</span>
                    <button className="btn small" onClick={() => setPending(i)}>中斷連線</button>
                  </>
                ) : <button className="btn small primary" onClick={() => connect(i)}>連線</button>}
            </Row>
          ))}
        </Section>
      ))}
      <Modal open={!!pending} onClose={() => setPending(undefined)} width={420} title={`中斷與 ${pending?.name ?? ""} 的連線?`}>
        <span className="muted">omixor 將停止從 {pending?.name} 讀取資料,相關的自動化與通知也會暫停。</span>
        <div className={"row gap8 " + css.end}>
          <button className="btn" onClick={() => setPending(undefined)}>取消</button>
          <button className="btn red" onClick={() => { const p = pending!; setPending(undefined); run(() => action("integration_set", { id: p.id, connected: false })); }}>中斷連線</button>
        </div>
      </Modal>
    </Form>
  );
}

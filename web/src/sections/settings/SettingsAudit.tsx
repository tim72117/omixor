// 設定 › 稽核紀錄:整台伺服器的稽核(核心 GET /api/admin/audit,只有伺服器管理員看得到這頁)。唯讀;篩選只在已經讀到的筆數裡找。
import { useState } from "react";
import { useActionQuery } from "../../api";
import { ErrorText } from "../../components/ErrorText";
import { SearchField } from "../../components/SearchField";
import { dateTime } from "../../lib/format";
import type { ActorView } from "../../types";
import { Form, Row, Section } from "./form";
import css from "./settings.module.css";

type AuditEntry = { id: number; at: string; userId: string; email: string; source?: string; actorRef?: ActorView; action: string; org?: string; detail?: Record<string, unknown> };

const LIMITS = [100, 500, 1000];
const who = (e: AuditEntry) => e.email || e.actorRef?.name || e.userId || "(未登入)";
const detailText = (e: AuditEntry) => (e.detail && Object.keys(e.detail).length ? JSON.stringify(e.detail) : "");

export function SettingsAudit() {
  const [limit, setLimit] = useState(LIMITS[0]);
  const [query, setQuery] = useState("");
  const [entries, error] = useActionQuery<AuditEntry[]>("audit_list", { limit });
  const q = query.trim().toLowerCase();
  const shown = (entries ?? []).filter((e) => !q || [who(e), e.action, e.org ?? "", detailText(e)].some((s) => s.toLowerCase().includes(q)));
  return (
    <Form width={900}>
      <Section header="稽核紀錄" icon="list.bullet.clipboard" footer={`顯示最近 ${limit} 筆裡符合的 ${shown.length} 筆(新的在上面)。`}>
        <Row>
          <div className="grow"><SearchField value={query} onChange={setQuery} placeholder="篩選執行者、動作、組織、內容" /></div>
          <select className="select" value={limit} onChange={(e) => setLimit(Number(e.target.value))}>
            {LIMITS.map((n) => <option key={n} value={n}>最近 {n} 筆</option>)}
          </select>
        </Row>
        {error && <Row><ErrorText>{error}</ErrorText></Row>}
        {!entries && !error && <Row><span className="muted">載入中…</span></Row>}
        {entries && shown.length === 0 && <Row><span className="muted">沒有符合的紀錄</span></Row>}
        {shown.map((e) => (
          <Row key={e.id} alignTop>
            <span className={"caption num muted " + css.w84 + " " + css.none}>{dateTime(e.at)}</span>
            <div className="col grow">
              <span className="row gap6 wrap caption">
                <span className="fw-medium">{who(e)}</span>
                <span className="mono">{e.action}</span>
                {e.org && <span className="muted">{e.org}</span>}
                {e.source && <span className="muted">· {e.source}</span>}
              </span>
              {detailText(e) && <span className={"caption mono muted " + css.selectable}>{detailText(e)}</span>}
            </div>
          </Row>
        ))}
      </Section>
    </Form>
  );
}

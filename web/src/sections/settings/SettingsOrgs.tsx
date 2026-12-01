// 設定 › 組織:新增、切換、改名組織,以及目前組織工作空間的各項設定入口(Swift 的 SettingsOrgsPane)
// 建立只有伺服器管理員、改外觀只有該組織的管理員(後端判斷,畫面照旗標顯示);刪除只能用 CLI
import { useEffect, useState } from "react";
import { useQuery, useRun } from "../../api";
import { createOrg, orgsQuery, updateOrg } from "../../server/orgs";
import { agentsQuery } from "../../server/agents";
import { cabinetQuery } from "../../server/cabinet";
import { issuesQuery } from "../../server/issues";
import { ErrorText } from "../../components/ErrorText";
import { Icon } from "../../components/Icon";
import { Modal, ModalTitle } from "../../components/Modal";
import { Pill } from "../../components/Pill";
import { color } from "../../lib/color";
import { useCanCreateOrg } from "../../auth/auth";
import { switchOrg } from "../../lib/switchOrg";
import { go } from "../../lib/nav";
import type { Organization } from "../../models";
import { CabinetLayoutEditor } from "../cabinet/CabinetLayoutEditor";
import { Form, Row, Section } from "./form";
import css from "./settings.module.css";
import { canGo, featuresNow } from "../../features";
import { fieldClass } from "../../components/Field";

const SYMBOLS = ["building.2", "graduationcap", "briefcase", "storefront", "hammer", "flask", "globe", "heart", "leaf", "star"];
const COLORS = ["blue", "teal", "green", "orange", "pink", "purple", "indigo", "gray"];
export function OrgBadge({ org, size = 24 }: { org: Pick<Organization, "symbol" | "color">; size?: number }) {
  return (
    <span className={css.orgBadge} style={{ width: size, height: size, borderRadius: size * 0.25, background: color(org.color) }}>
      <Icon name={org.symbol} size={size * 0.5} color="white" />
    </span>
  );
}

export function SettingsOrgs() {
  const { data: idx, error: idxErr } = useQuery(orgsQuery);
  const { data: agents } = useQuery(agentsQuery, { topics: ["orgs"] });
  const { data: cab, error: cabErr } = useQuery(cabinetQuery, { topics: ["orgs"] });
  const { data: issues } = useQuery(issuesQuery, { topics: ["orgs"] });
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<Organization>();
  const [editingLayout, setEditingLayout] = useState(false);
  const canCreate = useCanCreateOrg();
  const orgs = idx?.orgs ?? [];
  const cur = orgs.find((o) => o.id === idx?.current);
  const layout = Array.isArray(cab?.layout) ? cab!.layout : [];
  const n = (v: unknown[] | undefined) => (Array.isArray(v) ? v.length : "—");
  const setup = (title: string, icon: string, detail: string, onClick?: () => void) => (
    <Row label={<span className="row gap6"><Icon name={icon} size={13} />{title}</span>}>
      <span className="caption muted">{detail}</span>
      {onClick && <button className="btn" onClick={onClick}>設定…</button>}
    </Row>
  );
  return (
    <Form>
      <Section header="組織" footer="每個組織有自己的 Issue、虛擬角色與任務、文件櫃與結構、連線(登入也分開)。旁白批次與畫面上的範例資料是共用的。">
        {idxErr && <Row><ErrorText>{idxErr}</ErrorText></Row>}
        {orgs.map((o) => (
          <Row key={o.id}>
            <OrgBadge org={o} size={28} />
            <div className="col grow">
              <span className="row gap6"><span className={css.strong}>{o.name}</span>{o.id === idx?.current && <Pill text="使用中" color="green" />}</span>
              <span className="caption muted">{o.note || `id:${o.id}`}</span>
            </div>
            {o.id !== idx?.current && <button className="btn" onClick={() => switchOrg(o.id)}>切換</button>}
            {o.myRole === "admin" && <button className="btn" onClick={() => setEditing(o)}>編輯…</button>}
          </Row>
        ))}
        {canCreate && <Row><button className="btn link" onClick={() => setCreating(true)}><Icon name="plus" size={12} />新增組織…</button></Row>}
        <Row><span className="caption muted">{canCreate ? "" : "新增組織要由伺服器管理員操作;"}改名、圖示由該組織的管理員編輯;刪除組織要由伺服器管理員用命令列執行 omixor orgs delete 加組織 id。</span></Row>
      </Section>
      <Section header={`「${cur?.name ?? ""}」的工作空間`}>
        {canGo("automation") && setup("虛擬角色", "person.2", `${n(agents?.agents)} 個角色;角色設定、例行任務、文件存取範圍`, () => go("automation", "agents"))}
        {setup("文件櫃結構", "archivebox", cab ? `${layout.length} 個區塊、${layout.reduce((s, x) => s + x.tabs.length, 0)} 個頁籤` : cabErr ? "讀不到" : "—",
          cur?.myRole === "admin" ? () => setEditingLayout(true) : undefined /* 存結構要組織管理員 */)}
        {canGo("development") && featuresNow().enabled("development.issues") && setup("Issue", "exclamationmark.bubble", Array.isArray(issues) ? `${issues.filter((i) => i.status === "open").length} 件未解決` : "—", () => go("development", "issues"))}
      </Section>
      {creating && <NewOrgSheet onClose={() => setCreating(false)} />}
      {editing && <EditOrgSheet original={editing} onClose={() => setEditing(undefined)} />}
      {editingLayout && <CabinetLayoutEditor cabinet={cab} loadError={cabErr} onClose={() => setEditingLayout(false)} />}
    </Form>
  );
}

function SymbolColorPickers({ symbol, colorName, onSymbol, onColor }: { symbol: string; colorName: string; onSymbol: (s: string) => void; onColor: (c: string) => void }) {
  return (
    <>
      <div className={fieldClass}><span>圖示</span>
        <div className="row gap4 wrap">{SYMBOLS.map((s) => (
          <button key={s} className={"btn " + css.symbolBtn + (symbol === s ? " " + css.picked : "")} onClick={() => onSymbol(s)}><Icon name={s} size={15} /></button>
        ))}</div>
      </div>
      <div className={fieldClass}><span>顏色</span>
        <div className="row gap6">{COLORS.map((c) => (
          <button key={c} title={c} onClick={() => onColor(c)} className={css.swatch + (colorName === c ? " " + css.picked : "")} style={{ background: color(c) }} />
        ))}</div>
      </div>
    </>
  );
}

function NewOrgSheet({ onClose }: { onClose: () => void }) {
  const [name, setName] = useState("");
  const [symbol, setSymbol] = useState("building.2");
  const [col, setCol] = useState("indigo");
  const [switchNow, setSwitchNow] = useState(true);
  const { busy, error, run } = useRun();
  const create = () => run(async () => {
    const made = await createOrg({ name: name.trim(), symbol, color: col });
    onClose();
    if (switchNow) switchOrg(made.id); // 伺服器不管各人的目前組織,畫面自己切
  });
  return (
    <Modal open onClose={onClose} width={520}>
      <ModalTitle>新增組織</ModalTitle>
      <label className={fieldClass}><span>名稱</span><input className="input" autoFocus placeholder="例如 新產品實驗室" value={name} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && !e.nativeEvent.isComposing && name.trim() && create()} /></label>
      <SymbolColorPickers symbol={symbol} colorName={col} onSymbol={setSymbol} onColor={setCol} />
      <label className="row gap6"><input type="checkbox" checked={switchNow} onChange={(e) => setSwitchNow(e.target.checked)} />建立後切換過去</label>
      <ErrorText>{error}</ErrorText>
      <div className={"row gap8 " + css.end}>
        <button className="btn" onClick={onClose}>取消</button>
        <button className="btn primary" disabled={!name.trim() || busy} onClick={create}>建立</button>
      </div>
    </Modal>
  );
}

function EditOrgSheet({ original, onClose }: { original: Organization; onClose: () => void }) {
  const [draft, setDraft] = useState(original);
  useEffect(() => setDraft(original), [original]);
  const { busy, error, run } = useRun();
  return (
    <Modal open onClose={onClose} width={480}>
      <ModalTitle>編輯組織</ModalTitle>
      <label className={fieldClass}><span>名稱</span><input className="input" value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></label>
      <label className={fieldClass}><span>說明</span><input className="input" placeholder="選填" value={draft.note} onChange={(e) => setDraft({ ...draft, note: e.target.value })} /></label>
      <SymbolColorPickers symbol={draft.symbol} colorName={draft.color} onSymbol={(symbol) => setDraft({ ...draft, symbol })} onColor={(c) => setDraft({ ...draft, color: c })} />
      <div className="row gap8"><span className="caption muted">id</span><span className="mono">{draft.id}</span></div>
      <ErrorText>{error}</ErrorText>
      <div className={"row gap8 " + css.end}>
        <button className="btn" onClick={onClose}>取消</button>
        <button className="btn primary" disabled={!draft.name.trim() || busy} onClick={() => run(async () => { await updateOrg(draft.id, draft); onClose(); })}>儲存</button>
      </div>
    </Modal>
  );
}

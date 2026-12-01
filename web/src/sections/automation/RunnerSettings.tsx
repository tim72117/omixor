// 一台 runner 上各角色的自動執行設定(展開在「執行的電腦」那一列下面)。擁有者與組織管理員看得到;
// 只有擁有者能改自動執行、模型、推論強度、逾時,工作資料夾與 Bash 只能在那台電腦改。修改跟著 runner 下次回報套用。
import { useEffect, useState } from "react";
import { refreshTopics, useQuery, useRun } from "../../api";
import { runnerSettingsQuery, saveRunnerSetting } from "../../server/runners";
import { ErrorText } from "../../components/ErrorText";
import { fieldClass } from "../../components/Field";
import { Modal, ModalTitle } from "../../components/Modal";
import { Pill } from "../../components/Pill";
import type { RunnerEditable } from "../../models";
import css from "./automation.module.css";
import { useAuto } from "./autoShared";
import {
  EFFORTS, EFFORT_LABEL, MAX_TIMEOUT, MODELS, autoRunNeedsLocal, changeNote, editBlocked, editableOf, parseTimeout, sameEditable, settingRows, settingSummary, settleTimeout,
  type SettingRow,
} from "./runnerSettingsModel";

const RELOAD_MS = 5_000;

export function RunnerSettings({ runnerId }: { runnerId: string }) {
  const { data: v, error: err, reload } = useQuery(runnerSettingsQuery(runnerId), { topics: ["runners"] });
  const agents = useAuto().agents?.agents ?? [];
  const [editing, setEditing] = useState<string>();
  useEffect(() => {
    const t = window.setInterval(() => { if (document.visibilityState === "visible") reload(); }, RELOAD_MS);
    return () => window.clearInterval(t);
  }, [reload]);
  if (!v) return err ? <ErrorText>{err}</ErrorText> : <span className="caption muted">讀取中…</span>;
  const blocked = editBlocked(v);
  const rows = v.supported ? settingRows(agents, v) : [];
  const edited = rows.find((r) => r.id === editing);
  return (
    <div className={"col gap6 " + css.runLog}>
      <ErrorText>{err}</ErrorText>
      {blocked && <span className="caption muted">{blocked}</span>}
      {rows.map((r) => <SettingLine key={r.id} row={r} canEdit={!blocked} edit={() => setEditing(r.id)} />)}
      {edited && !blocked && <SettingSheet runnerId={runnerId} row={edited} onClose={() => setEditing(undefined)} />}
    </div>
  );
}

function SettingLine({ row, canEdit, edit }: { row: SettingRow; canEdit: boolean; edit: () => void }) {
  const note = row.change && changeNote(row.change);
  return (
    <div className="col">
      <div className="row gap8 wrap">
        <span className={css.w120 + " ellipsis"} title={row.id}>{row.name}</span>
        <span className="caption muted grow">{settingSummary(row.setting)}</span>
        {note && <Pill text={note.label} color={note.color} />}
        {canEdit && <button className="btn small" disabled={row.change?.status === "pending"} onClick={edit}>設定…</button>}
      </div>
      {note?.detail && <span className="caption muted">{note.detail}</span>}
    </div>
  );
}

function SettingSheet({ runnerId, row, onClose }: { runnerId: string; row: SettingRow; onClose: () => void }) {
  // 打開當下看到的版本:之後本機改了,送出時會被擋下,不覆蓋
  const [original] = useState(row.setting);
  const [draft, setDraft] = useState<RunnerEditable>(() => editableOf(row.setting));
  const [custom, setCustom] = useState(!MODELS.includes(row.setting.model));
  // 逾時編輯中保留原字串(清得掉、打得完),離開欄位才收進範圍
  const [timeoutText, setTimeoutText] = useState(String(row.setting.timeoutMinutes));
  const timeout = parseTimeout(timeoutText);
  const { busy, error, run } = useRun();
  const set = (p: Partial<RunnerEditable>) => setDraft((d) => ({ ...d, ...p }));
  const localOnly = autoRunNeedsLocal(original);
  const next = timeout === undefined ? undefined : { ...draft, timeoutMinutes: timeout };
  const save = () => next && run(async () => {
    await saveRunnerSetting(runnerId, { agentId: row.id, ...next, model: next.model.trim(), baseRevision: original.revision });
    refreshTopics(["runners"]);
    onClose();
  });
  return (
    <Modal open onClose={onClose} width={560}>
      <ModalTitle>「{row.name}」的自動執行</ModalTitle>
      <label className={"row gap6" + (localOnly ? " " + css.inactive : "")}>
        <input type="checkbox" disabled={localOnly} checked={draft.autoRun} onChange={(e) => set({ autoRun: e.target.checked })} />
        開啟自動執行(派發後自動領取並以這個角色身分處理)
      </label>
      {original.workdir && (
        <span className="caption muted">
          這個角色有工作資料夾,自動執行只能在那台電腦打開(omixor-runner config agent {row.id} --auto on);網頁只能關。
        </span>
      )}
      <div className="grid g2">
        <label className={fieldClass}><span>模型</span>
          <select className="select" value={custom ? "custom" : draft.model} onChange={(e) => {
            const full = e.target.value === "custom";
            setCustom(full);
            set({ model: full ? "claude-" : e.target.value });
          }}>
            {MODELS.map((m) => <option key={m} value={m}>{m || "CLI 預設"}</option>)}
            <option value="custom">完整 id…</option>
          </select>
          {custom && <input className="input" value={draft.model} aria-label="模型 id" onChange={(e) => set({ model: e.target.value })} />}
        </label>
        <label className={fieldClass}><span>推論強度</span>
          <select className="select" value={draft.effort} onChange={(e) => set({ effort: e.target.value })}>
            <option value="">CLI 預設</option>
            {EFFORTS.map((x) => <option key={x} value={x}>{EFFORT_LABEL[x]}({x})</option>)}
          </select>
        </label>
      </div>
      <label className="row gap6">逾時
        <input className={"input " + css.w80} type="number" min={1} max={MAX_TIMEOUT} value={timeoutText} aria-invalid={!next}
          onChange={(e) => setTimeoutText(e.target.value)} onBlur={() => setTimeoutText(settleTimeout)} />分鐘(超過就停止並回報需要協助)
      </label>
      {!next && <ErrorText>逾時要填 1 到 {MAX_TIMEOUT} 的整數分鐘。</ErrorText>}
      <span className="caption muted">
        工作資料夾:{original.workdir || "沒有(只用 omixor 工具)"} · Bash:{original.allowBash ? "允許" : "不允許"}。這兩項只能在那台電腦改。
      </span>
      <ErrorText>{error}</ErrorText>
      <div className="row gap8">
        <div className="grow" />
        <button className="btn" onClick={onClose}>取消</button>
        <button className="btn primary" disabled={busy || !next || sameEditable(next, editableOf(original))} onClick={save}>送出</button>
      </div>
    </Modal>
  );
}

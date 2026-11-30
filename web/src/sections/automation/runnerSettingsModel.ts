// 「角色設定」(某台 runner 上各角色的自動執行設定)的純邏輯:列出角色、摘要、能不能改、修改結果的說明。
// 不碰 React、不碰網路,node 測試直接跑(contract/runnerSettings.test.ts)。
import type { RunnerAgentSetting, RunnerEditable, RunnerSettingChange, RunnerSettingsView } from "../../models";
import { parseIntIn, settleIntIn } from "../../lib/intInput.ts";

export const EFFORTS = ["low", "medium", "high", "xhigh", "max"];
export const EFFORT_LABEL: Record<string, string> = { low: "低", medium: "中", high: "高", xhigh: "很高", max: "最高" };
export const MODELS = ["", "opus", "sonnet", "haiku"];
export const MAX_TIMEOUT = 480;

/** 逾時輸入框的原字串 → 分鐘;空的、不是整數、超出 1…MAX_TIMEOUT 回 undefined(不能送出) */
export const parseTimeout = (raw: string): number | undefined => parseIntIn(raw, 1, MAX_TIMEOUT);

/** 離開逾時輸入框時收進 1…MAX_TIMEOUT(空的原樣保留) */
export const settleTimeout = (raw: string): string => settleIntIn(raw, 1, MAX_TIMEOUT);

/** 沒設定過的角色:手動、CLI 預設、只用 omixor 工具 */
export const blankSetting = (agentId: string): RunnerAgentSetting =>
  ({ agentId, autoRun: false, model: "", effort: "", timeoutMinutes: 30, workdir: "", allowBash: false, revision: "" });

export type SettingRow = { id: string; name: string; setting: RunnerAgentSetting; change?: RunnerSettingChange };

/** 組織的角色,各自配上這台回報的設定與最近的修改(回報裡有、組織已經沒有的角色不列) */
export function settingRows(agents: { id: string; name: string }[], v: Pick<RunnerSettingsView, "agents" | "changes">): SettingRow[] {
  const settings = new Map(v.agents.map((s) => [s.agentId, s]));
  const changes = new Map(v.changes.map((c) => [c.agentId, c]));
  return agents.map((a) => ({ id: a.id, name: a.name, setting: settings.get(a.id) ?? blankSetting(a.id), change: changes.get(a.id) }));
}

/** 設定的一行摘要 */
export function settingSummary(s: RunnerAgentSetting): string {
  const parts = [s.autoRun ? "自動執行" : "手動", s.model || "預設模型"];
  if (s.effort) parts.push(`推論${EFFORT_LABEL[s.effort] ?? s.effort}`);
  parts.push(s.workdir ? `資料夾 ${s.workdir}${s.allowBash ? "(含 Bash)" : ""}` : "只用 omixor 工具");
  parts.push(`逾時 ${s.timeoutMinutes} 分`);
  return parts.join(" · ");
}

/** 為什麼整台不能改(能改回 undefined)。只決定畫面,真正的檢查在核心與 runner 本機 */
export function editBlocked(v: Pick<RunnerSettingsView, "supported" | "online" | "remoteControl" | "isOwner">): string | undefined {
  if (!v.supported) return "這台的 omixor-runner 版本不回報角色設定,更新後才看得到。";
  if (!v.isOwner) return "只有這台電腦的擁有者可以改設定。";
  if (!v.online) return "這台目前離線,不能改設定。";
  if (!v.remoteControl) return "要先在那台電腦執行 omixor-runner config remote on,才能從網頁改設定。";
  return undefined;
}

/** 有工作資料夾而且目前沒開自動執行:只能在那台電腦打開(core/model 的 RunnerEnableNeedsLocal) */
export const autoRunNeedsLocal = (s: Pick<RunnerAgentSetting, "workdir" | "autoRun">) => s.workdir !== "" && !s.autoRun;

export const editableOf = ({ autoRun, model, effort, timeoutMinutes }: RunnerEditable): RunnerEditable => ({ autoRun, model, effort, timeoutMinutes });

export const sameEditable = (a: RunnerEditable, b: RunnerEditable) =>
  a.autoRun === b.autoRun && a.model === b.model && a.effort === b.effort && a.timeoutMinutes === b.timeoutMinutes;

const REASON: Record<string, string> = {
  remoteOff: "那台電腦沒有打開允許遠端",
  localOnly: "有工作資料夾的角色只能在那台電腦打開自動執行",
  invalid: "設定值不合法或找不到角色",
  failed: "那台電腦存檔失敗,請看它的輸出",
};

/** 最近一次修改的狀態:顯示文字與顏色 */
export function changeNote(c: RunnerSettingChange): { label: string; color: string; detail?: string } {
  const wanted = `${c.autoRun ? "自動執行" : "手動"} · ${c.model || "預設模型"}${c.effort ? ` · 推論${EFFORT_LABEL[c.effort] ?? c.effort}` : ""} · 逾時 ${c.timeoutMinutes} 分`;
  switch (c.status) {
    case "pending": return { label: "等待套用", color: "blue", detail: wanted };
    case "applied": return { label: "已套用", color: "green" };
    case "conflict": return { label: "未套用:本機已改過", color: "orange", detail: "以那台電腦目前的設定為準,需要的話再改一次。" };
    case "rejected": return { label: "未套用", color: "red", detail: REASON[c.reason ?? "failed"] ?? REASON.failed };
    case "expired": return { label: "沒有回覆", color: "gray", detail: "runner 沒有在一分鐘內回覆,請確認它在執行,再看一次目前的設定。" };
  }
}

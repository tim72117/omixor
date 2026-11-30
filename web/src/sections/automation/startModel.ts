// 「開始」確認框的純邏輯:預覽內容的標籤、角色定義和那台電腦核可過的版本比起來、能不能按開始。node 測試直接跑(contract/startConfirm.test.ts)。
import type { ContentPart, RunnerAgentSetting, TaskPreview } from "../../models";

const PART_LABEL: Record<string, string> = {
  title: "標題", instructions: "任務說明", result: "結果", note: "備註", link: "相關連結", body: "內文", meta: "欄位",
  comment: "留言", item: "子項", decision: "決定", timeline: "時間軸", message: "訊息",
};

export const partHeading = (p: ContentPart) => `${p.ref} · ${PART_LABEL[p.kind] ?? p.kind}${p.author ? ` · ${p.author}` : ""}`;
export const partText = (p: ContentPart) => (p.hidden ? "[你沒有權限看這段內容]" : p.text);

/** 角色定義的提醒:和那台核可的版本一樣 = null。elevated = 那台給這個角色工作資料夾或 Bash */
export function roleNotice(settings: RunnerAgentSetting[], agentId: string, roleDigest: string): { elevated: boolean; text: string } | null {
  const s = settings.find((a) => a.agentId === agentId);
  if (s?.approvedRole === roleDigest) return null;
  const elevated = !!(s && (s.workdir || s.allowBash));
  const text = s?.approvedRole
    ? "角色定義改過:和這台電腦核可過的版本不一樣。開始表示接受下面這份定義(只這一次)。"
    : "角色定義沒有在這台電腦核可過。開始表示接受下面這份定義(只這一次)。";
  return { elevated, text };
}

/** 內容太多、server 沒辦法整份涵蓋時不能從網頁開始 */
export const startBlocked = (v: Pick<TaskPreview, "digest">) =>
  v.digest ? "" : "相關內容太多,沒辦法整份確認;請拆小任務或減少相關連結。";

export const hasHidden = (parts: ContentPart[]) => parts.some((p) => p.hidden);

/** 角色定義的全部內容(會進系統提示詞與例行任務的欄位) */
export function roleSections(v: Pick<TaskPreview, "agent">): { heading: string; text: string }[] {
  const g = v.agent;
  return [
    { heading: "名稱與職責", text: `${g.name}${g.role ? `\n${g.role}` : ""}` },
    { heading: "指示", text: g.instructions || "(空白)" },
    ...(g.routines ?? []).map((r) => ({ heading: `例行任務 · ${r.title}${r.enabled ? "" : "(停用)"}`, text: r.instructions || "(空白)" })),
  ];
}

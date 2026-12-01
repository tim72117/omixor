// 編輯角色的純邏輯(AutoAgents 的 EditSheet 用;contract/agentModel.test.ts):
// 角色是整筆儲存,開著畫面時別人改過,核心回 409(code = agentChanged,current 是目前的角色),畫面不丟掉填的內容。
import { ApiError } from "../../lib/http.ts";
import type { Agent } from "../../models/domain.ts";

const EDITABLE = {
  name: "名稱", role: "職責", symbol: "圖示", color: "顏色", active: "啟用", instructions: "角色設定", docAccess: "文件櫃存取範圍", routines: "例行任務",
} as const;
type Field = keyof typeof EDITABLE;

/** 可以直接改的複本 */
export const agentDraft = (a: Agent): Agent => ({ ...a, routines: a.routines.map((r) => ({ ...r })), docAccess: { ...(a.docAccess ?? {}) } });

/** 是不是「別人先改過(或刪掉)」;刪掉的沒有 current */
export function agentConflict(e: unknown): { current?: Agent } | undefined {
  return e instanceof ApiError && e.status === 409 && e.data?.code === "agentChanged" ? { current: e.data.current } : undefined;
}

/** 內容比較用:key 順序不管;排程自己會改的 lastRunAt 與 createdAt 不算 */
const content = (v: unknown) => JSON.stringify(v, (k, x) => {
  if (k === "lastRunAt" || k === "createdAt") return undefined;
  return x && typeof x === "object" && !Array.isArray(x) ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => a.localeCompare(b))) : x;
});
const same = (a: unknown, b: unknown) => content(a) === content(b);

/**
 * 把草稿搬到最新的角色上:我沒改的欄位用最新的,我改過的保留。
 * clashes 是兩邊都改而且結果不同的欄位名稱(畫面上是我的版本,要讓使用者知道再存會蓋掉)。
 */
export function rebaseAgentDraft(base: Agent, draft: Agent, latest: Agent): { draft: Agent; clashes: string[] } {
  const was = agentDraft(base), now = agentDraft(latest);
  const mine = (Object.keys(EDITABLE) as Field[]).filter((f) => !same(draft[f], was[f]));
  return {
    draft: agentDraft({ ...now, ...Object.fromEntries(mine.map((f) => [f, draft[f]])) }),
    clashes: mine.filter((f) => !same(now[f], was[f]) && !same(now[f], draft[f])).map((f) => EDITABLE[f]),
  };
}

export const conflictText = (c: { current?: Agent }) => c.current
  ? "這個角色在你打開編輯之後被別人改過了,所以沒有儲存。你填的內容還在。"
  : "這個角色已經被刪除,所以沒有儲存。你填的內容還在畫面上,需要的話先複製下來。";

export const rebasedText = (clashes: string[]) => clashes.length
  ? `已併入最新內容。「${clashes.join("、")}」兩邊都改過,畫面上是你的版本,按「儲存」會蓋掉別人的修改。`
  : "已併入別人的修改,確認內容後再按「儲存」。";

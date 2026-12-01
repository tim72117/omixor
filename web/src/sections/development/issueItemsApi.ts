// Issue 子項的資料 hook 與回報(純邏輯在 itemModel.ts,呼叫在 server/issues.ts)。權限、可見性、錯誤訊息都由後端判斷。
import { useMemo } from "react";
import { useQuery } from "../../api";
import type { IssueItem, ItemWaitKind } from "../../models";
import { itemsQuery, reportItem } from "../../server/issues";
import { sortItems } from "./itemModel";

/** 某張 Issue 的全部子項(含完成、取消;依序號)。後端資料變了(任何人改了子項)就重讀;error 是後端的訊息 */
export function useIssueItems(issueKey: string): { items: IssueItem[] | undefined; error: string | undefined; reload: () => void } {
  const { data, error, reload } = useQuery(itemsQuery(issueKey), { throttleMs: 500 });
  // 換到讀不到的 Issue:不顯示上一張的子項
  const shown = error !== undefined && data?.issue !== issueKey ? undefined : data;
  const items = useMemo(() => shown && sortItems(shown.items), [shown]);
  return { items, error, reload };
}

/** 回報完成:證據一定要填(文字) */
export const reportDone = (id: string, evidence: string, note?: string) =>
  reportItem(id, { status: "done", evidence, ...(note ? { note } : {}) });

/** 回報卡住:原因必填;等待對象選填 */
export const reportBlocked = (id: string, blockReason: string, waitForKind?: ItemWaitKind, waitFor?: string) =>
  reportItem(id, { status: "blocked", ...(blockReason ? { blockReason } : {}), ...(waitForKind ? { waitForKind } : {}), ...(waitFor ? { waitFor } : {}) });

/** 放回待領取(或解除卡住) */
export const releaseItem = (id: string) => reportItem(id, { status: "todo" });

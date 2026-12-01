// 待決定 / 需要協助的資料 hook(純邏輯在 decisionModel.ts,呼叫在 server/decisions.ts)。
// 撤回、重新開啟的按鈕要 account 的 features 宣告了對應名稱才開放;摘要(summaries)沒有後端。
import { useQuery } from "../../api";
import { accountQuery } from "../../server/account";
import * as decisions from "../../server/decisions";
import type { Decision } from "../../models";
import { buildAddArgs, buildAnswerArgs, type AnswerInput, type NewDraft } from "./decisionModel";
import { useIsOrgAdmin } from "./issueApi";

/** 全部待決定(含已處理、已撤回;篩選在畫面端)。資料變了就重讀;reload 手動重讀 */
export function useDecisions(): { list: Decision[] | undefined; total: number; error: string | undefined; reload: () => void } {
  const { data, error, reload } = useQuery(decisions.decisionsQuery({}), { throttleMs: 500 });
  return { list: data?.decisions, total: data?.total ?? 0, error, reload };
}

/** 目前使用者(能力偵測用 features;web console 的使用者都是人) */
export function useViewer() {
  const { data: acc } = useQuery(accountQuery);
  const isAdmin = useIsOrgAdmin();
  return { viewer: { me: acc?.self, isAdmin, isHuman: true }, features: acc?.features };
}

export const addDecision = (d: NewDraft) => decisions.addDecision(buildAddArgs(d));
export const answerDecision = (d: Pick<Decision, "id" | "kind">, a: AnswerInput) => decisions.answerDecision(d.id, buildAnswerArgs(d, a));

/** 某張 Issue 的決定(Issue 詳情的摘要用;讀不到就當作沒有) */
export function useIssueDecisions(issueKey: string): Decision[] | undefined {
  const { data, error } = useQuery(decisions.decisionsQuery({ issue: issueKey }), { throttleMs: 500 });
  return error !== undefined ? [] : data?.decisions;
}

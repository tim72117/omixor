// 待決定 / 需要協助 → 核心 REST /api/orgs/{org}/decisions。權限與可見性由後端判斷。
import type { Decision, DecisionKind, DecisionOption } from "../models/domain.ts";
import type { Issue } from "../sections/development/issueModel.ts";
import { DECISION_LIMIT } from "../sections/development/decisionModel.ts";
import { changed, get, post } from "./client.ts";
import { pick, query, seg } from "./args.ts";
import { paramQuery } from "./query.ts";

/** total 最多算到 DECISION_LIMIT(REST 回全部,超過的提示數字不顯示) */
export type DecisionsResult = { total: number; decisions: Decision[] };

/** 全部(含已處理、已撤回;篩選在畫面端);issue:只列某張 Issue 的 */
export async function listDecisions(filter: { issue?: string } = {}): Promise<DecisionsResult> {
  const list: Decision[] = (await get("/decisions" + query(filter, ["issue"]))) ?? [];
  return { total: Math.min(list.length, DECISION_LIMIT), decisions: list };
}
export const decisionsQuery = paramQuery("decisions", listDecisions);

const one = (id: string, action: string) => `/decisions/${seg(id)}/${action}`;

export type NewDecision = { kind: DecisionKind; title: string; body?: string; options?: Omit<DecisionOption, "id">[]; sourceIssue?: string };
export const addDecision = (input: NewDecision) =>
  changed(post<Decision>("/decisions", pick(input, ["kind", "title", "body", "options", "sourceIssue"])));

export type DecisionAnswer = { answer: string; note?: string; evidence?: string };
export const answerDecision = (id: string, input: DecisionAnswer) =>
  changed(post<Decision>(one(id, "answer"), pick(input, ["answer", "note", "evidence"])));

export const withdrawDecision = (id: string) => changed(post<Decision>(one(id, "withdraw")));
export const reopenDecision = (id: string) => changed(post<Decision>(one(id, "reopen")));
export const decisionToIssue = (id: string) =>
  changed(post<{ issue: Issue; decision: Decision; message?: string }>(one(id, "to-issue")));

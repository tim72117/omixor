// Issue 與子項 → 核心 REST /api/orgs/{org}/issues。接受、放回的規則在核心 service/issue_accept.go:
// 已被別人接受、已關閉 409,放回只有接受者或組織管理員 403,畫面照顯示後端的訊息。
import type { Issue, Priority } from "../sections/development/issueModel.ts";
import type { IssueItem, ItemWaitKind } from "../models/domain.ts";
import { changed, get, post } from "./client.ts";
import { pick, query, seg, type Args } from "./args.ts";
import { listQuery, paramQuery } from "./query.ts";

const issue = (i: any): Issue => ({ ...i, labels: i?.labels ?? [], comments: i?.comments ?? [] });
const issues = (l: any): Issue[] => (Array.isArray(l) ? l.map(issue) : []);

const one = (id: unknown, rest = "") => `/issues/${seg(id)}${rest}`;
/** 子項 key 是「<Issue key>.<序號>」 */
const itemPath = (key: string, rest: string) => one(key.slice(0, key.lastIndexOf(".")), `/items/${seg(key)}/${rest}`);

export const listIssues = async (q = "") => issues(await get("/issues" + q));
export const issuesQuery = listQuery("issues", () => listIssues());

/** 側邊欄「開發進度」的徽章:未解決的緊急、高優先 Issue(沒有是空的) */
export async function developmentBadges(): Promise<Record<string, number>> {
  const n = (await listIssues()).filter((i) => i.status === "open" && (i.priority === "urgent" || i.priority === "high")).length;
  return n ? { development: n } : {};
}

export type IssueFilter = { q?: string; status?: string; label?: string; priority?: string; repo?: string; assignee?: string; project?: string; sort?: string };
export type IssueCounts = Record<"open" | "closed" | "all", number>;
/** 篩選、排序在後端(核心的 model.QueryIssues);counts、total 只看專案範圍,其他條件不影響 */
export type IssueSearch = { issues: Issue[]; total: number; counts: IssueCounts };

export async function searchIssues(filter: IssueFilter): Promise<IssueSearch> {
  const all = await listIssues(query(filter, ["project"]));
  const list = await listIssues(query(filter, ["q", "status", "priority", "label", "repo", "assignee", "project", "sort"]));
  const count = (s: string) => all.filter((i) => i.status === s).length;
  return { issues: list, total: all.length, counts: { all: all.length, open: count("open"), closed: count("closed") } };
}
export const issueSearchQuery = paramQuery("issueSearch", searchIssues);

export type BoardColumnKey = "todo" | "doing" | "done";
/** 看板的一欄(同核心的 model.BoardColumn) */
export type BoardColumn = { key: BoardColumnKey; title: string; dropStatus: "open" | "closed" | null; issues: Issue[] };
/** 看板(同核心 GET /api/orgs/{org}/issues/board 的 model.IssueBoard) */
export type IssueBoard = { columns: BoardColumn[]; labels: string[]; total: number; matched: number };

export async function issueBoard(filter: Omit<IssueFilter, "status" | "sort">): Promise<IssueBoard> {
  const b = await get("/issues/board" + query(filter, ["q", "priority", "label", "repo", "assignee", "project"]));
  return { ...b, labels: b?.labels ?? [], columns: (b?.columns ?? []).map((c: any) => ({ ...c, issues: issues(c.issues) })) };
}
export const issueBoardQuery = paramQuery("issueBoard", issueBoard);

/** 垃圾桶:已刪除的 Issue(只有 web 管理員) */
export const listTrash = () => listIssues("?deleted=1");

export type IssueRefInfo = { id: string; key: string; deleted: boolean };
/** 後端解析 Issue 編號(舊的 key、垃圾桶裡的 Issue);找不到丟 404 的 ApiError */
export async function resolveIssueRef(ref: string): Promise<IssueRefInfo> {
  const i = await get(one(ref));
  return { id: i.id, key: i.key, deleted: !!i.deletedAt };
}

export type NewIssueInput = { title: string; body?: string; priority?: Priority; labels?: string[]; repo?: string; project?: string };
export const createIssue = (input: NewIssueInput) =>
  changed(post("/issues", pick(input, ["title", "body", "priority", "labels", "repo", "project"])).then(issue));

/** 要改的欄位(version:樂觀鎖);comment 是加一則留言 */
export type IssueChange = {
  title?: string; body?: string; status?: string; priority?: string; labels?: string[]; repo?: string; project?: string; assignee?: string;
  version?: number; comment?: string;
};

export function editIssue(id: string, change: IssueChange): Promise<Issue | undefined> {
  return changed((async () => {
    const patch = pick(change, ["title", "body", "status", "priority", "labels", "repo", "project", "assignee", "version"]);
    let out: unknown;
    if (Object.keys(patch).some((k) => k !== "version")) out = await post(one(id), patch);
    if (typeof change.comment === "string") out = await post(one(id, "/comments"), { text: change.comment });
    return out ? issue(out) : undefined;
  })());
}

/** 接受(你成為負責人、Issue 進行中) */
export const acceptIssue = (id: string) => changed(post(one(id, "/accept")).then(issue));
/** 放回(取消負責人、退回待處理) */
export const releaseIssue = (id: string) => changed(post(one(id, "/release")).then(issue));
export const deleteIssue = (id: string) => changed(post(one(id, "/delete")));
export const restoreIssue = (id: string) => changed(post(one(id, "/restore")).then(issue));
export const purgeIssue = (id: string) => changed(post(one(id, "/purge")));

// ---- 子項(權限、可見性、錯誤訊息都由後端判斷)

export type IssueItemsResult = { issue: string; total: number; open: number; items: IssueItem[] };

export async function listItems(issueKey: string, includeDone: boolean): Promise<IssueItemsResult> {
  const items: IssueItem[] = (await get(one(issueKey, "/items" + (includeDone ? "?includeDone=1" : "")))) ?? [];
  return { issue: issueKey, total: items.length, open: items.filter((i) => i.status !== "done" && i.status !== "canceled").length, items };
}
/** 某張 Issue 的全部子項(含完成、取消) */
export const itemsQuery = paramQuery("issueItems", (issueKey: string) => listItems(issueKey, true));

/** 領取(開始做);負責人是角色時後端會排任務並發憑證(畫面不處理憑證) */
export const claimItem = (key: string) => changed(post<{ item: IssueItem; message?: string }>(itemPath(key, "claim")));

export type ItemReport = { status: "todo" | "done" | "blocked"; evidence?: string; note?: string; blockReason?: string; waitForKind?: ItemWaitKind; waitFor?: string };
export const reportItem = (key: string, report: ItemReport) =>
  changed(post<IssueItem>(itemPath(key, "report"), pick(report as Args, ["status", "evidence", "note", "blockReason", "waitForKind", "waitFor"])));

/** 取消子項(放棄這項工作) */
export const cancelItem = (key: string) => changed(post<IssueItem>(itemPath(key, "cancel")));

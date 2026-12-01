// 虛擬角色與任務 → 核心 REST /api/orgs/{org}/agents、agent-tasks。
// 讀:組織成員;改角色、取消、退回待領取、回覆、轉移任務、立刻排例行任務:組織管理員(核心判斷,成員得 403);
// 派任務:管理員派給任何角色,成員要組織鏈上有 user → agent 的邊(核心判斷,403 的句子說明可以派給誰)。
// 不提供領取、回報(角色憑證與領取驗證碼只給角色與外部執行者);自動執行是外部的 omixor-runner,它的狀態與紀錄在 runners.ts。
import type { Agent, AgentsView, AgentTask } from "../models/domain.ts";
import { changed, client, get, post } from "./client.ts";
import { pick, seg } from "./args.ts";
import { listQuery } from "./query.ts";

const listAgents = async (): Promise<Agent[]> => (await get("/agents")) ?? [];
const listTasks = async (): Promise<AgentTask[]> => (await get("/agent-tasks")) ?? [];

/** 角色、全部任務、我能不能管理(只決定畫面顯不顯示按鈕;權限由核心判斷) */
export async function agentsOverview(): Promise<AgentsView> {
  const [agents, tasks, canEdit] = await Promise.all([listAgents(), listTasks(), client().isAdmin()]);
  return { agents, tasks, canEdit };
}
export const agentsQuery = listQuery("agents", agentsOverview);

/** 側邊欄「AI 自動化」的徽章:需要協助(blocked)的任務數(沒有是空的) */
export async function agentBadges(): Promise<Record<string, number>> {
  const n = (await listTasks()).filter((t) => t.status === "blocked").length;
  return n ? { automation: n } : {};
}

/** 「複製給 Claude Code」的那段話:以角色身分領取待領取任務,或只處理指定的任務 */
export function promptText(agent: { id: string; name: string }, task?: string): string {
  const who = `omixor 的虛擬角色「${agent.name}」(id: ${agent.id})`;
  return task
    ? `請以 ${who}處理任務 ${task}:用 agent_task_claim 領取,照角色設定與任務說明完成,過程用 agent_task_report 回報,做完把結果回報成 done;開 Issue 或留言時帶 agent: ${agent.id}。`
    : `請以 ${who}工作:用 agent_task_claim 依序領取它的待領取任務,照角色設定與任務說明完成並用 agent_task_report 回報,直到沒有任務為止;開 Issue 或留言時帶 agent: ${agent.id}。`;
}

/** 讀角色清單產生那段話(找不到角色時用 id) */
export async function agentPrompt(agentId: string, task?: string): Promise<string> {
  const agent = (await listAgents()).find((a) => a.id === agentId);
  return promptText(agent ?? { id: agentId, name: agentId }, task);
}

const AGENT_FIELDS = ["id", "name", "role", "symbol", "color", "instructions", "active", "routines", "docAccess"];
/** baseRevision 是樂觀鎖(讀到的 revision):別人改過或刪掉核心回 409(code = agentChanged、current) */
export const saveAgent = (agent: Partial<Agent> & { baseRevision?: string }) =>
  changed(post<Agent>("/agents", pick(agent, [...AGENT_FIELDS, "baseRevision"])));
/** 名下有任務時核心回 409(code = agentHasTasks、taskCounts),錯誤照丟,畫面據此開「轉移給…」 */
export const deleteAgent = (id: string, transferTo?: string) => changed(post(`/agents/${seg(id)}/delete`, pick({ transferTo }, ["transferTo"])));
export const runRoutine = (agentId: string, routineId: string) => changed(post(`/agents/${seg(agentId)}/routines/${seg(routineId)}/run`));

const task = (id: string, rest: string) => `/agent-tasks/${seg(id)}/${rest}`;

export type NewTask = { agentId: string; title: string; instructions?: string; priority?: string; issue?: string };
export const createTask = (input: NewTask) => changed(post<AgentTask>("/agent-tasks", pick(input, ["agentId", "title", "instructions", "priority", "issue"])));
export const cancelTask = (id: string) => changed(post(task(id, "cancel")));
export const requeueTask = (id: string) => changed(post(task(id, "requeue")));
export const replyTask = (id: string, text: string) => changed(post(task(id, "reply"), { text }));
export const transferTasks = (input: { from: string; to: string; scope?: string }) => changed(post("/agent-tasks/transfer", pick(input, ["from", "to", "scope"])));

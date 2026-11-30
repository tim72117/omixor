// 虛擬角色與任務(view agents、action agent_*、tool agent_task_create)→ 核心 REST /api/orgs/{org}/agents、agent-tasks。給 adapter.ts 用。
// 讀:組織成員;改角色、取消、退回待領取、回覆、轉移任務、立刻排例行任務:組織管理員(核心判斷,成員得 403);
// 派任務:管理員派給任何角色,成員要組織鏈上有 user → agent 的邊(核心判斷,403 的句子說明可以派給誰)。
// 不提供領取、回報(角色憑證與領取驗證碼只給角色與外部執行者);自動執行是外部的 omixor-runner,它的狀態與紀錄在 runners.ts。
import type { Call } from "./adapter.ts";
import { pick, seg, type Args } from "./args.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES;agent_prompt 只是產生文字,不列) */
export const AGENT_WRITES = [
  "agent_upsert", "agent_delete", "agent_routine_run", "agent_task_cancel", "agent_task_requeue", "agent_task_reply", "agent_task_transfer", "agent_task_create",
];

const AGENT_FIELDS = ["id", "name", "role", "symbol", "color", "instructions", "active", "routines", "docAccess"];

/** 側邊欄「AI 自動化」的徽章:需要協助(blocked)的任務數(同 console 的 blockedTasks;沒有是空的) */
export async function agentBadges(call: Call): Promise<Record<string, number>> {
  const tasks = ((await call.get("/agent-tasks")) ?? []) as { status?: string }[];
  const n = tasks.filter((t) => t.status === "blocked").length;
  return n ? { automation: n } : {};
}

/** view agents:角色、全部任務、我能不能管理(只決定畫面顯不顯示按鈕;權限由核心判斷) */
export async function agentsView(call: Call) {
  const [agents, tasks, canEdit] = await Promise.all([call.get("/agents"), call.get("/agent-tasks"), call.isAdmin()]);
  return { agents: agents ?? [], tasks: tasks ?? [], canEdit };
}

/** 「複製給 Claude Code」的那段話(同 console 的 agent_prompt):以角色身分領取待領取任務,或只處理指定的任務 */
export function agentPrompt(agent: { id: string; name: string }, task?: string): string {
  const who = `omixor 的虛擬角色「${agent.name}」(id: ${agent.id})`;
  return task
    ? `請以 ${who}處理任務 ${task}:用 agent_task_claim 領取,照角色設定與任務說明完成,過程用 agent_task_report 回報,做完把結果回報成 done;開 Issue 或留言時帶 agent: ${agent.id}。`
    : `請以 ${who}工作:用 agent_task_claim 依序領取它的待領取任務,照角色設定與任務說明完成並用 agent_task_report 回報,直到沒有任務為止;開 Issue 或留言時帶 agent: ${agent.id}。`;
}

/** 不認得的名稱回 undefined */
export async function agentTool(call: Call, name: string, args: Args): Promise<unknown> {
  const task = (id: unknown, rest: string) => `/agent-tasks/${seg(id)}/${rest}`;
  switch (name) {
    case "agent_upsert": return call.post("/agents", pick(args, AGENT_FIELDS));
    // 名下有任務時核心回 409(code = agentHasTasks、taskCounts),錯誤照丟,畫面據此開「轉移給…」
    case "agent_delete": return call.post(`/agents/${seg(args.id)}/delete`, pick(args, ["transferTo"]));
    case "agent_routine_run": return call.post(`/agents/${seg(args.agent)}/routines/${seg(args.routine)}/run`);
    case "agent_prompt": {
      const agent = ((await call.get("/agents")) as { id: string; name: string }[] ?? []).find((a) => a.id === args.agent);
      return { text: agentPrompt(agent ?? { id: String(args.agent ?? ""), name: String(args.agent ?? "") }, args.task as string | undefined) };
    }
    case "agent_task_create": return call.post("/agent-tasks", { agentId: args.assign_to, ...pick(args, ["title", "instructions", "priority", "issue"]) });
    case "agent_task_cancel": return call.post(task(args.id, "cancel"));
    case "agent_task_requeue": return call.post(task(args.id, "requeue"));
    case "agent_task_reply": return call.post(task(args.id, "reply"), pick(args, ["text"]));
    case "agent_task_transfer": return call.post("/agent-tasks/transfer", pick(args, ["from", "to", "scope"]));
  }
  return undefined;
}

// omixor-runner 的狀態、執行紀錄、遠端指令與角色設定(view runners、action runner_run、runner_task_preview、runner_command、runner_settings、runner_setting_save)
// → 核心 REST /api/orgs/{org}/runners、runner-runs。
// 給 adapter.ts 用。看得到哪些紀錄、日誌給誰、誰能下指令都由核心判斷。指令只有動作、任務編號與確認過的內容版本;
// 角色設定只送得出自動執行、模型、推論強度、逾時(工作資料夾與 Bash 只能在那台電腦改)。
import type { Call } from "./adapter.ts";
import { pick, seg, type Args } from "./args.ts";

export const RUNNER_WRITES = ["runner_command", "runner_setting_save"];

/** view runners:這個組織的 runner 與最近的執行紀錄 */
export async function runnersView(call: Call) {
  const [runners, runs] = await Promise.all([call.get("/runners"), call.get("/runner-runs")]);
  return { runners: runners ?? [], runs: runs ?? [] };
}

/** 不認得的名稱回 undefined */
export async function runnerTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "runner_run": return call.get(`/runners/${seg(args.runner)}/runs/${seg(args.run)}`);
    case "runner_command": return call.post(`/runners/${seg(args.runner)}/command`, pick(args, ["action", "taskId", "digest"]));
    case "runner_task_preview": return call.get(`/agent-tasks/${seg(args.taskId)}/preview`);
    case "runner_settings": return call.get(`/runners/${seg(args.runner)}/settings`);
    case "runner_setting_save":
      return call.post(`/runners/${seg(args.runner)}/settings`, pick(args, ["agentId", "autoRun", "model", "effort", "timeoutMinutes", "baseRevision"]));
  }
  return undefined;
}

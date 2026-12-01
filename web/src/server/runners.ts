// omixor-runner 的狀態、執行紀錄、遠端指令與角色設定 → 核心 REST /api/orgs/{org}/runners、runner-runs。
// 看得到哪些紀錄、日誌給誰、誰能下指令都由核心判斷。指令只有動作、任務編號與確認過的內容版本;
// 角色設定只送得出自動執行、模型、推論強度、逾時(工作資料夾與 Bash 只能在那台電腦改)。
import type { RunnerEditable, RunnerRun, RunnerSettingsView, RunnersView, TaskPreview } from "../models/domain.ts";
import { changed, get, post } from "./client.ts";
import { pick, seg } from "./args.ts";
import { listQuery, paramQuery } from "./query.ts";

const runner = (id: string, rest: string) => `/runners/${seg(id)}/${rest}`;

/** 這個組織的 runner 與最近的執行紀錄 */
export async function runnersOverview(): Promise<RunnersView> {
  const [runners, runs] = await Promise.all([get("/runners"), get("/runner-runs")]);
  return { runners: runners ?? [], runs: runs ?? [] };
}
export const runnersQuery = listQuery("runners", runnersOverview);

export const runnerRun = (runnerId: string, runId: string) => get<RunnerRun>(runner(runnerId, `runs/${seg(runId)}`));
export const runnerRunQuery = paramQuery("runnerRun", (a: { runner: string; run: string }) => runnerRun(a.runner, a.run));

export const taskPreview = (taskId: string) => get<TaskPreview>(`/agent-tasks/${seg(taskId)}/preview`);

export const runnerSettings = (runnerId: string) => get<RunnerSettingsView>(runner(runnerId, "settings"));
export const runnerSettingsQuery = paramQuery("runnerSettings", runnerSettings);

export type RunnerCommand = { action: string; taskId?: string; digest?: string };
export const sendRunnerCommand = (runnerId: string, command: RunnerCommand) =>
  changed(post(runner(runnerId, "command"), pick(command, ["action", "taskId", "digest"])));

export type RunnerSettingInput = RunnerEditable & { agentId: string; baseRevision: string };
export const saveRunnerSetting = (runnerId: string, input: RunnerSettingInput) =>
  changed(post(runner(runnerId, "settings"), pick(input, ["agentId", "autoRun", "model", "effort", "timeoutMinutes", "baseRevision"])));

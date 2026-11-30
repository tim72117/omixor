// CI 狀態的名稱與中文標籤(GitHub Actions 的 run、GitLab 的 pipeline / job)。不依賴 React 與瀏覽器(contract/serverAdapter.test.ts)。
// 畫面元件、omixor server 的資料轉換(server/github.ts、gitlab.ts、codeRepos.ts)共用這一份:狀態的中文只在這裡翻,
// 核心回的是英文代碼與原始狀態(GitHub 的 status / conclusion、GitLab 的 status)。

/** 統一的建置狀態(畫面依此決定圖示與顏色) */
export type BuildState = "success" | "failure" | "running" | "canceled" | "other";

// MARK: - GitHub

/** run 是不是還沒結束 */
export const ghRunning = (status: string) => status !== "completed";

/** 統一的英文狀態:queued / running / success / failure / cancelled / skipped / timed_out / action_required,其他照結論或狀態原文(同核心的 GHRun.StateName) */
export function ghState(status: string, conclusion?: string | null): string {
  if (ghRunning(status)) return ["queued", "waiting", "pending"].includes(status) ? "queued" : "running";
  return conclusion ?? status;
}

const GH_STATE_LABEL: Record<string, string> = {
  queued: "排隊中", running: "執行中", success: "成功", failure: "失敗", cancelled: "已取消", skipped: "略過", timed_out: "逾時", action_required: "待處理",
};

export const ghStateLabel = (status: string, conclusion?: string | null) => {
  const s = ghState(status, conclusion);
  return GH_STATE_LABEL[s] ?? s;
};

/** 建置狀態:沒結束 = running;失敗類(含 startup_failure)= failure;成功;取消、略過 = canceled;其他 = other */
export function ghBuildState(status: string, conclusion?: string | null): BuildState {
  if (ghRunning(status)) return "running";
  switch (conclusion ?? "") {
    case "success": return "success";
    case "failure": case "timed_out": case "startup_failure": return "failure";
    case "cancelled": case "skipped": return "canceled";
  }
  return "other";
}

// MARK: - GitLab

const GL_STATUS_LABEL: Record<string, string> = {
  created: "已建立", waiting_for_resource: "等待資源", preparing: "準備中", pending: "排隊中", running: "執行中", success: "成功",
  failed: "失敗", canceled: "已取消", canceling: "取消中", skipped: "略過", manual: "手動", scheduled: "排程",
};

export const glStatusLabel = (s: string) => GL_STATUS_LABEL[s] ?? s;

const GL_SOURCE_LABEL: Record<string, string> = {
  push: "push", web: "手動", trigger: "觸發", schedule: "排程", api: "API", external: "外部", pipeline: "上游 pipeline",
  parent_pipeline: "上層 pipeline", chat: "聊天", webide: "Web IDE", merge_request_event: "MR", external_pull_request_event: "外部 PR",
};

export const glSourceLabel = (s: string) => GL_SOURCE_LABEL[s] ?? s;

export const glRunning = (s: string) => ["created", "waiting_for_resource", "preparing", "pending", "running", "canceling"].includes(s);

export function glBuildState(status: string): BuildState {
  switch (status) {
    case "success": return "success";
    case "failed": return "failure";
    case "canceled": case "canceling": case "skipped": return "canceled";
    case "manual": case "scheduled": return "other";
  }
  return glRunning(status) ? "running" : "other";
}

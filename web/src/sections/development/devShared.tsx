// 開發進度頁內部共用:分頁、跨分頁狀態、倉庫設定入口(Swift 的 DevShared.swift;概覽與 PR 用的指標、小元件在 samples/development/)。
import { createContext, useContext } from "react";
import { go } from "../../lib/nav";
import { EmptyState } from "../../components/EmptyState";
import { SIcon } from "../../components/SIcon";
import css from "./devShared.module.css";
import type { SetMode } from "../../lib/nav";
import type { IssueFilters } from "./issueFilters";
import type { DecisionFilters } from "./decisionModel";
import type { NeedsHelpData } from "../automation/needsHelpApi";

export { DEV_TABS, type BuiltinDevTab, type DevTab } from "./tabs";
import type { DevTab } from "./tabs";

export type DevModel = {
  tab: DevTab; setTab: (t: DevTab) => void;
  /** 選中的 Issue 存在網址(?issue=):使用者點選預設 push(上一頁回到上一個選的),自動選取 / 解析 / 刪除後取消請傳 "replace" */
  selectedIssue?: string; setSelectedIssue: (id?: string, mode?: SetMode) => void;
  /** Repositories 選的 repo(「平台:key」,例如 github:owner/name、gitlab:42) */
  selectedRepo?: string; setSelectedRepo: (id?: string) => void;
  showIssue: (id: string) => void;
  /** 打開 Repositories 並選這個 repo(「平台:key」;undefined = 只切到分頁) */
  showRepo: (id?: string) => void;
  /** 看板與 Issue 分頁共用的篩選(切換分頁時保留;status 只有 Issue 分頁用) */
  issueFilters: IssueFilters; setIssueFilters: (patch: Partial<IssueFilters>) => void;
  /** 待決定分頁的篩選與選中的 DEC 編號;showDecisions 打開分頁並只看某張 Issue 的(Issue 詳情的決定摘要用) */
  decisionFilters: DecisionFilters; setDecisionFilters: (patch: Partial<DecisionFilters>) => void;
  selectedDecision?: string; setSelectedDecision: (id?: string) => void;
  showDecisions: (issueKey: string) => void;
  /** 需要處理的任務(AI 自動化同一份資料):依 Issue 分組給看板卡、列表列、詳情用;showIssueHelp 打開 Issue 詳情並停在「需要協助」 */
  help: NeedsHelpData;
  showIssueHelp: (id: string) => void;
};
export const DevCtx = createContext<DevModel | null>(null);
export const useDev = () => useContext(DevCtx)!;

// MARK: - Issue 的倉庫篩選(Issue 分頁與看板共用;Swift 的 IssueRepoOptions;篩選膠囊在 issueFilters.tsx)

/** 選單去重用的鍵:不分大小寫(平台前綴保留,github:x 與 gitlab:x 是不同倉庫) */
export const repoKey = (r: string) => r.trim().toLowerCase();
/** 篩選「未標記倉庫」用的值,同核心的 model.IssueFilterNone(含括號,CleanRepo 不接受,不會和真的 repo 名稱撞到) */
export const NO_REPO = "(none)";

/** Issue 用到的倉庫(去重:不分大小寫,保留第一次出現的寫法),依字母排序 */
export function usedRepos(issues: { repo?: string }[]): string[] {
  const m = new Map<string, string>();
  for (const i of issues) if (i.repo && !m.has(repoKey(i.repo))) m.set(repoKey(i.repo), i.repo);
  return [...m.values()].sort((a, b) => a.localeCompare(b));
}

// MARK: - 程式碼倉庫設定的入口(Repositories 分頁用)

/** 跳到 設定 › 程式碼倉庫(SettingsView 以 focusId 決定打開的分頁) */
export const openRepoSettings = () => go("settings", "repos").catch(() => undefined);

/** 分頁頂端的小按鈕:管理連線與追蹤的 repo / 專案 */
export function ManageReposButton() {
  return <button className="btn" title="在 設定 › 程式碼倉庫 管理連線與追蹤的 repo / 專案" onClick={openRepoSettings}><SIcon name="gearshape" size={12} />管理倉庫</button>;
}

/** 還沒設定、沒登入或沒追蹤時的空狀態,附「前往設定」按鈕 */
export function RepoSetupEmpty({ title, message, icon = "chevron.left.forwardslash.chevron.right" }: { title: string; message: string; icon?: string }) {
  return (
    <EmptyState title={title} icon={icon} message={
      <span className={"col " + css.setupEmpty}>
        <span>{message}</span>
        <button className="btn primary" onClick={openRepoSettings}>前往 設定 › 程式碼倉庫</button>
      </span>
    } />
  );
}

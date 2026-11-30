// 開發進度的分頁清單(獨立成純 ts:contract 測試在 node 跑,不能 import React 元件)。
// Repositories(功能 development.repos,選用模組 integrations):GitHub 與 GitLab 追蹤中的 repo 一起列;
// 原本的 GitHub、GitLab 分頁已併進來(舊連結的 focusId "github" / "gitlab" 改開 Repositories)
import { pluginTabs, tabId } from "../../modules/registry.ts";

export type BuiltinDevTab = "board" | "issues" | "repos" | "decisions";
/** 內建分頁加上 plugin 登記的分頁 id(modules/registry.ts 的 pluginTabs("development"),例如 jira) */
export type DevTab = BuiltinDevTab | (string & {});
export const DEV_TABS: { id: BuiltinDevTab; label: string; icon: string }[] = [
  { id: "board", label: "看板", icon: "rectangle.split.3x1" },
  { id: "issues", label: "Issue", icon: "exclamationmark.bubble" },
  { id: "repos", label: "Repositories", icon: "shippingbox" },
  { id: "decisions", label: "待決定", icon: "questionmark.bubble" },
];

export const BUILTIN_IDS: string[] = DEV_TABS.map((d) => d.id);

/** plugin 登記的分頁(例如 jira;資料夾刪掉就沒有) */
export const pluginDevTabs = (): { id: string; label: string; icon: string }[] =>
  pluginTabs("development").map((t) => ({ id: tabId(t), label: t.label, icon: t.icon ?? "square.grid.2x2" }));

/** 內建分頁 + plugin 的分頁(是否顯示由功能開關、後端能力、模組判斷) */
export const devTabIds = (): string[] => [...BUILTIN_IDS, ...pluginDevTabs().map((t) => t.id)];


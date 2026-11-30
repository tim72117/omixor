// AI 自動化頁的分頁清單(獨立成純 ts:contract 測試在 node 跑,不能 import React 元件)。
import { pluginTabs, tabId } from "../../modules/registry.ts";

export type AutoTabDef = { id: string; label: string };

/** 內建分頁(順序就是畫面的順序;plugin 登記的分頁接在後面) */
export const BUILTIN_TABS: AutoTabDef[] = [
  { id: "agents", label: "虛擬角色" }, { id: "dispatch", label: "派發" }, { id: "help", label: "需要處理" }, { id: "log", label: "執行日誌" },
  { id: "chain", label: "組織鏈" },
];

/** 內建分頁 + plugin 登記的分頁(是否顯示由 useFeatureTabs 依功能開關、後端能力、模組判斷;plugin 資料夾刪掉就少一個) */
export const automationTabs = (): AutoTabDef[] => [...BUILTIN_TABS, ...pluginTabs("automation").map((t) => ({ id: tabId(t), label: t.label }))];

/** 這個分頁 id 是 plugin 登記的(不是內建的) */
export const isPluginTab = (id: string): boolean => !BUILTIN_TABS.some((t) => t.id === id) && pluginTabs("automation").some((t) => tabId(t) === id);

/** 功能開關的 key:需要處理、執行日誌沒有自己的功能開關,跟派發;其他(含 plugin 的分頁)是 automation.<分頁> */
export const automationFeatureKey = (id: string): string => `automation.${id === "help" || id === "log" ? "dispatch" : id}`;

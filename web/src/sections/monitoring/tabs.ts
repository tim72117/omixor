// 監控與告警頁的分頁清單(獨立成純 ts:contract 測試在 node 跑,不能 import React 元件)。
import { pluginTabs, tabId } from "../../modules/registry.ts";

export type MonitoringTab = { id: string; title: string; icon: string };

/** 分頁都由 plugin 登記(是否顯示由 useFeatureTabs 依功能開關、後端能力、模組判斷;plugin 資料夾刪掉就少一個) */
export const monitoringTabs = (): MonitoringTab[] => pluginTabs("monitoring").map((t) => ({ id: tabId(t), title: t.label, icon: t.icon ?? "square.grid.2x2" }));

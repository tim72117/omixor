// 顯示 plugin 在某頁面的分頁內容:元件是 lazy 的,分頁真的被選到才下載。
import { Suspense } from "react";
import { EmptyState } from "../components/EmptyState";
import { pluginTabs, tabId } from "./registry";

/** 這個分頁不是 plugin 的(例如 plugin 已移除)就什麼都不畫 */
export function PluginTab({ section, tab }: { section: string; tab: string }) {
  const t = pluginTabs(section).find((x) => tabId(x) === tab);
  if (!t) return null;
  const View = t.component;
  return <Suspense fallback={<EmptyState title="讀取中…" icon="cloud" />}><View /></Suspense>;
}

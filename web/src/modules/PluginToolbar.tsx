// 標題列右側:顯示各 plugin 登記的小元件(lazy,沒有 plugin 就什麼都不畫)。
import { Suspense } from "react";
import { useFeatures } from "../features";
import { pluginToolbar } from "./registry";

export function PluginToolbar() {
  const flags = useFeatures();
  if (flags.loading) return null; // 還不知道掛了哪些模組
  return (
    <Suspense fallback={null}>
      {pluginToolbar(flags.hasModule).map((Item, i) => <Item key={i} />)}
    </Suspense>
  );
}

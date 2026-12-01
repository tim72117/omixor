// 工具列的時間範圍(原本在 sections/monitoring/MonitoringView.tsx;只有範例分頁用)
import { useView } from "../sampleStubs";
import { TIME_RANGE } from "../../models";
import type { Nav } from "../../types";

export function useTimeRange(): { key: string; label: string; seconds: number } {
  const [nav] = useView<Nav>("nav");
  const key = nav?.timeRange ?? "24h";
  const r = TIME_RANGE[key];
  return { key, label: r?.label ?? key, seconds: r?.seconds ?? 86400 };
}

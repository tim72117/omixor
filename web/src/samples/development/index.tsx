// 開發進度的範例分頁:概覽、Pull Requests。復原方式見 ../README.md。
// 掛回去時放在 DevelopmentView 的 DevCtx.Provider 裡面(兩個分頁也用 useDev() 的 setTab、showIssue)。
import { useState, type ReactNode } from "react";
import type { DevModel } from "../../sections/development/devShared";
import { DevOverviewTab } from "./DevOverviewTab";
import { DevPullRequestsTab } from "./DevPullRequestsTab";
import { SampleDevCtx, type SampleDevModel } from "./devSampleShared";

export const SAMPLE_DEV_TABS = [
  { id: "overview", label: "概覽", icon: "chart.bar.xaxis" },
  { id: "pulls", label: "Pull Requests", icon: "arrow.triangle.pull" },
];

/** 範例分頁的狀態;setTab 用開發進度頁的(切到 pulls、board) */
export function useSampleDevModel(setTab: DevModel["setTab"]): SampleDevModel {
  const [selectedPR, setSelectedPR] = useState<number>();
  const [prRepoFilter, setPrRepoFilter] = useState<string>();
  const [highlightedItem, setHighlightedItem] = useState<string>();
  return {
    selectedPR, setSelectedPR, prRepoFilter, setPrRepoFilter, highlightedItem, setHighlightedItem,
    showPR: (id) => { setSelectedPR(id); setTab("pulls"); },
    showRepoPRs: (repo) => { setPrRepoFilter(repo); setSelectedPR(undefined); setTab("pulls"); },
    showItem: (id) => { setHighlightedItem(id); setTab("board"); },
  };
}

export function SampleDevProvider({ setTab, children }: { setTab: DevModel["setTab"]; children: ReactNode }) {
  return <SampleDevCtx.Provider value={useSampleDevModel(setTab)}>{children}</SampleDevCtx.Provider>;
}

export function SampleDevTab({ tab }: { tab: string }) {
  return tab === "pulls" ? <DevPullRequestsTab /> : <DevOverviewTab />;
}

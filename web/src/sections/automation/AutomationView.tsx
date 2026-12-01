// AI 自動化:虛擬角色與派給它們的工作。分頁:虛擬角色/派發/需要處理/執行日誌/組織鏈,加上 plugin 登記的(Swift 的 AutomationView)
// 待核准、自動化流程、執行紀錄、成效是範例資料,在 samples/automation/。
import { useEffect, useMemo } from "react";
import { useRouteChoice, useRouteParam } from "../../lib/nav";
import { useQuery } from "../../api";
import { agentsQuery } from "../../server/agents";
import { PageHeader } from "../../components/PageHeader";
import { Segmented } from "../../components/Segmented";
import { ViewState } from "../../components/ViewState";
import { arr } from "../../models";
import type { SectionProps } from "../index";
import { AutoAgents } from "./AutoAgents";
import { AutoChain } from "./AutoChain";
import { AutoDispatch } from "./AutoDispatch";
import { AutoHelp } from "./AutoHelp";
import { AutoLog } from "./AutoLog";
import css from "./automation.module.css";
import { AutoCtx, type AutoData } from "./autoShared";
import { needsHelpTasks, taskNeedsHelp } from "./needsHelpModel";
import { useFeatureTabs } from "../../features";
import { backendHas } from "../../server/scope";
import { PluginTab } from "../../modules/PluginTab";
import { automationFeatureKey, automationTabs, isPluginTab } from "./tabs";

/** 分頁 id:內建的加上 plugin 登記的(例如粉絲專頁,見 modules/facebook) */
type Tab = string;

export default function AutomationView({ focusId, clearFocus }: SectionProps) {
  const agentsView = useQuery(agentsQuery, { topics: ["orgs"] });
  const [agents, agentsErr] = agentsView;
  const data: AutoData = useMemo(() => ({
    agents: agents && Array.isArray(agents.agents) ? { agents: agents.agents, tasks: arr(agents.tasks), canEdit: agents.canEdit } : undefined,
    // 讀取失敗也算「有結果」:否則讀不到時頁面永遠停在載入中(錯誤顯示在分頁上)
    agentsError: agentsErr,
    loaded: agents !== undefined || !!agentsErr,
  }), [agents, agentsErr]);
  // 分頁與選中的角色存在網址(#/automation?tab=dispatch&agent=…):重新整理、上一頁都會還原;切分頁用 replace
  const ALL = automationTabs();
  const [rawTab, setRawTab] = useRouteChoice<Tab>("tab", ALL.map((t) => t.id), "agents");
  const tabs = useFeatureTabs(ALL.map((t) => t.id), rawTab, setRawTab, automationFeatureKey);
  const hasLog = backendHas("automation.log"); // 執行日誌的功能開關跟派發走,舊版 server 沒有這個頁籤另外看能力清單
  const tabOn = (t: Tab) => tabs.on(t) && (t !== "log" || hasLog);
  const shown: Tab = tabs.shown === "log" && !hasLog ? "dispatch" : tabs.shown;
  const tab: Tab = shown, setTab = tabs.select;
  const [selectedAgent, setSelectedAgent] = useRouteParam("agent");
  // 需要處理頁籤要標示的任務(?task=…)
  const [focusTask, setFocusTask] = useRouteParam("task");
  const openHelp = (id: string) => { setFocusTask(id); setTab("help"); };
  // 執行日誌頁籤:?run=<runId> 展開那一筆;篩選(?logRole、?outcome)由頁籤自己管
  const openTaskPage = (t: { agentId: string }) => { setSelectedAgent(t.agentId); setTab("agents"); };
  /** 跨頁跳轉:focusId 可能是角色或任務的 id */
  const open = (id: string): boolean => {
    if (id === "agents") { setTab("agents"); return true; }
    if (isPluginTab(id)) { setTab(id); return true; } // 其他頁跳到 plugin 的分頁(例如 facebook)
    const ag = data.agents;
    if (ag?.agents.some((a) => a.id === id)) { setSelectedAgent(id); setTab("agents"); return true; }
    const task = ag?.tasks.find((x) => x.id.toLowerCase() === id.toLowerCase());
    if (task && taskNeedsHelp(task)) { openHelp(task.id); return true; }
    if (task) { setSelectedAgent(task.agentId); setTab("agents"); return true; }
    return false;
  };
  useEffect(() => {
    if (!focusId) return;
    if (open(focusId) || data.loaded) clearFocus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId, data.loaded, data.agents ? 1 : 0]);

  const blocked = needsHelpTasks(data.agents?.tasks ?? []).length;
  const tabTitle = (t: (typeof ALL)[number]) =>
    t.id === "help" && blocked > 0 ? `${t.label}(${blocked})` : t.label;

  return (
    <AutoCtx.Provider value={data}>
      <div className={"col " + css.page}>
        <PageHeader title="AI 自動化" subtitle="虛擬角色、派給它們的工作與組織鏈。">
          <div className={"tabscroll " + css.tabs}><Segmented value={tab} onChange={setTab} options={ALL.filter((t) => tabOn(t.id)).map((t) => ({ value: t.id, label: tabTitle(t) }))} /></div>
        </PageHeader>
        <div className={"col " + css.page}>
          <ViewState<unknown> view={agentsView} what="AI 自動化">{() => <>
          {tab === "agents" ? <AutoAgents selection={selectedAgent} setSelection={setSelectedAgent} />
            : tab === "dispatch" ? <AutoDispatch openTask={openTaskPage} openHelp={openHelp} openLog={() => setTab("log")} />
            : tab === "help" ? <AutoHelp focusId={focusTask} openTask={openTaskPage} />
            : tab === "log" ? <AutoLog openTask={(id) => { const t = data.agents?.tasks.find((x) => x.id === id); if (t) openTaskPage(t); }} />
            : tab === "chain" ? <AutoChain />
            : <PluginTab section="automation" tab={tab} />}
          </>}</ViewState>
        </div>
      </div>
    </AutoCtx.Provider>
  );
}

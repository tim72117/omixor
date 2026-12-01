// 開發進度:看板 / Issue / Repositories / 待決定(Swift 的 DevelopmentView.swift;概覽與 Pull Requests 是範例資料,在 samples/development/)
// Repositories 是 GitHub 與 GitLab 追蹤中的 repo(原本的 GitHub、GitLab 分頁併進來),只看資料;
// 連線、登入與追蹤的 repo / 專案在 設定 › 程式碼倉庫(sections/settings/SettingsRepos.tsx)。
import { useEffect, useState } from "react";
import { useRouteChoice, useRouteParam, type SetMode } from "../../lib/nav";
import { Segmented } from "../../components/Segmented";
import { SIcon } from "../../components/SIcon";
import { OmixorProvider } from "../../lib/directory";
import { useQuery } from "../../api";
import { issuesQuery } from "../../server/issues";
import type { SectionProps } from "..";
import { DevCtx, type DevModel } from "./devShared";
import { BUILTIN_IDS, DEV_TABS, devTabIds, pluginDevTabs } from "./tabs";
import { DevBoardTab } from "./DevBoardTab";
import { DevIssuesTab } from "./DevIssuesTab";
import { findIssue, KEY_RE, UUID_RE } from "./issueModel";
import { resolveIssueRef } from "../../server/issues";
import { ISSUE_FILTERS_DEFAULT, type IssueFilters } from "./issueFilters";
import { DevDecisionsTab } from "./DevDecisionsTab";
import { HELP_SECTION } from "./IssueHelp";
import { useDecisions } from "./decisionApi";
import { useNeedsHelp } from "../automation/needsHelpApi";
import { pendingCount } from "../automation/needsHelpModel";
import { countByStatus, DECISION_FILTERS_DEFAULT, type DecisionFilters } from "./decisionModel";
import { DevReposTab } from "./DevReposTab";
import { useFeatureTabs } from "../../features";
import { layoutClass } from "../../components/Layout";
import { backendDevTabs } from "../../server/scope";
import { PluginTab } from "../../modules/PluginTab";

export default function DevelopmentView(props: SectionProps) {
  return <OmixorProvider><Development {...props} /></OmixorProvider>;
}

function Development({ focusId, clearFocus }: SectionProps) {
  // 分頁與選中的 Issue 存在網址(#/development?tab=issues&issue=…):重新整理、上一頁都會還原;切分頁不新增歷史,選 Issue 會
  const [rawTab, setRawTab] = useRouteChoice<string>("tab", devTabIds(), "board");
  // 分頁依系統設定;選的分頁關了就顯示第一個開著的。Repositories 的 key(development.repos)是選用模組 integrations 登記的:
  // 後端沒編進模組時清單沒有這個 key → 不顯示
  const ids = backendDevTabs(devTabIds());
  const tabs = useFeatureTabs(ids, rawTab, setRawTab, (t) => (t === "decisions" ? undefined : `development.${t}`)); // 待決定分頁沒有功能開關,永遠顯示
  const tab = ids.includes(tabs.shown) ? tabs.shown : ids.includes("issues") ? "issues" : (ids[0] ?? "board"), setTab = tabs.select; // console 沒有 Issue 分頁(已搬到 omixor server)時退到剩下的第一個
  const [selectedIssue, setSelectedIssueParam] = useRouteParam("issue");
  const [, setSection] = useRouteParam("section"); // 詳情要停在哪一段(目前只有 help);換選 Issue 就清掉
  const setSelectedIssue = (id?: string, mode: SetMode = "push") => { setSelectedIssueParam(id, mode); setSection(undefined); };
  const help = useNeedsHelp();
  const decisions = useDecisions(); // 只為了待決定分頁標籤上的數字(分頁自己也讀一次;見 DevDecisionsTab)
  const [selectedRepo, setSelectedRepo] = useState<string>();
  const [issueFilters, setIssueFiltersState] = useState<IssueFilters>(ISSUE_FILTERS_DEFAULT);
  const [decisionFilters, setDecisionFiltersState] = useState<DecisionFilters>(DECISION_FILTERS_DEFAULT);
  const [selectedDecision, setSelectedDecision] = useState<string>();
  const all = useQuery(issuesQuery);
  const issues = all.data ?? [], issuesReady = all.data !== undefined || all.error !== undefined;

  // 待決定分頁的數字:待處理的決定 + 需要處理的任務(任務那邊的判斷在 needsHelpModel)
  const pending = pendingCount(countByStatus(decisions.list ?? []).open, help.tasks.length);
  const model: DevModel = {
    tab, setTab, selectedIssue, setSelectedIssue,
    selectedRepo, setSelectedRepo,
    issueFilters, setIssueFilters: (patch) => setIssueFiltersState((f) => ({ ...f, ...patch })),
    decisionFilters, setDecisionFilters: (patch) => setDecisionFiltersState((f) => ({ ...f, ...patch })),
    selectedDecision, setSelectedDecision,
    showDecisions: (issueKey) => { setDecisionFiltersState({ ...DECISION_FILTERS_DEFAULT, status: "all", issue: issueKey }); setSelectedDecision(undefined); setTab("decisions"); },
    showIssue: (id) => { setSelectedIssue(id); setTab("issues"); },
    help, showIssueHelp: (id) => { setSelectedIssue(id); setSection(HELP_SECTION); setTab("issues"); },
    showRepo: (id) => { if (id) setSelectedRepo(id); setTab("repos"); },
  };

  // 其他頁跳過來時:focusId 可能是 Issue id 或 key、Repositories 的 repo(「github:owner/name」「gitlab:專案」)、
  // "issues"、"repos"(舊的 "github"、"gitlab" 分頁也改開 Repositories)
  useEffect(() => {
    if (!focusId || !issuesReady) return;
    const issue = findIssue(issues, focusId); // id、目前的 key 都找得到
    if (issue) model.showIssue(issue.id);
    else if (focusId === "issues") setTab("issues");
    else if (focusId === "repos" || focusId === "github" || focusId === "gitlab") model.showRepo();
    else if (/^(github|gitlab):./.test(focusId)) model.showRepo(focusId);
    else if (UUID_RE.test(focusId) || KEY_RE.test(focusId)) {
      // 清單裡沒有:可能是舊的 key(搬過專案)或垃圾桶裡的;請後端解析。解析得到才選中,不管結果都要清掉 focus,免得一直卡著
      resolveIssueRef(focusId).then((r) => { if (!r.deleted) model.showIssue(r.id); }).catch(() => undefined).finally(clearFocus);
      return;
    }
    clearFocus(); // 什麼都對不上:清掉,不要一直留著
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId, issuesReady]);

  return (
    <DevCtx.Provider value={model}>
      <div className={layoutClass.page}>
        <div className="tabbar">
          <Segmented value={tab} onChange={setTab} options={[...DEV_TABS, ...pluginDevTabs()].filter((d) => ids.includes(d.id) && tabs.on(d.id)).map((d) => ({ value: d.id, label: <><SIcon name={d.icon} size={12} />{d.label}{d.id === "decisions" && pending > 0 ? `(${pending})` : ""}</> }))} />
        </div>
        <div className={layoutClass.page}>
          {tab === "board" && <DevBoardTab />}
          {tab === "issues" && <DevIssuesTab />}
          {tab === "repos" && <DevReposTab />}
          {tab === "decisions" && <DevDecisionsTab />}
          {!BUILTIN_IDS.includes(tab) && <PluginTab section="development" tab={tab} />}
        </div>
      </div>
    </DevCtx.Provider>
  );
}

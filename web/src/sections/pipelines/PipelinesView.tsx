// CI/CD:分頁由 plugin 登記(目前是旁白發佈,見 modules/voice;Swift 的 PipelinesView.swift)。
// 執行紀錄、部署、環境是範例資料,在 samples/pipelines/。
import { useEffect } from "react";
import { Segmented } from "../../components/Segmented";
import { OmixorProvider } from "../../lib/directory";
import { useRouteChoice } from "../../lib/nav";
import type { SectionProps } from "..";
import { useFeatureTabs } from "../../features";
import { PluginTab } from "../../modules/PluginTab";
import { pipelinesTabs } from "./tabs";
import s from "./pipelines.module.css";
import { layoutClass } from "../../components/Layout";


export default function PipelinesView(props: SectionProps) {
  return <OmixorProvider><Pipelines {...props} /></OmixorProvider>;
}

function Pipelines({ focusId, clearFocus }: SectionProps) {
  // 分頁存在網址(#/pipelines?tab=voice):重新整理、上一頁都會還原;切分頁不新增歷史
  const TABS = pipelinesTabs();
  const [rawTab, setRawTab] = useRouteChoice("tab", TABS.map((x) => x.value), TABS[0]?.value ?? "");
  const tabs = useFeatureTabs(TABS.map((x) => x.value), rawTab, setRawTab, (x) => `pipelines.${x}`);
  const tab = tabs.shown, setTab = tabs.select;

  // 從其他頁跳過來:focusId 是分頁 id(例如 voice);對不上就清掉
  useEffect(() => {
    if (!focusId) return;
    if (TABS.some((x) => x.value === focusId)) setTab(focusId);
    clearFocus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId]);

  return (
    <div className={layoutClass.page}>
      <div className={"row wrap " + s.header}>
        <div className={"col " + s.gap2}>
          <div className="page-title">CI/CD</div>
          <div className="muted">旁白發佈</div>
        </div>
        <span className="grow" />
        <Segmented value={tab} onChange={setTab} options={TABS.filter((x) => tabs.on(x.value))} />
      </div>
      <div className={layoutClass.page}>
        {tab && <PluginTab section="pipelines" tab={tab} />}
      </div>
    </div>
  );
}

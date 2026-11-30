// 伺服器與服務:分頁由 plugin 登記(目前是 GCP 的 Cloud Run,見 modules/gcp;Swift 的 InfrastructureView.swift)。
// 服務、伺服器、服務地圖是範例資料,在 samples/infrastructure/。
import { useEffect, useState } from "react";
import { Segmented } from "../../components/Segmented";
import { OmixorProvider } from "../../lib/directory";
import type { SectionProps } from "..";
import { PluginTab } from "../../modules/PluginTab";
import { pluginTabs, tabId } from "../../modules/registry";
import { useFeatureTabs } from "../../features";
import css from "./infrastructure.module.css";
import { layoutClass } from "../../components/Layout";

/** 分頁都由 plugin 登記(是否顯示由 useFeatureTabs 依功能開關、後端能力、模組判斷) */
const allTabs = () => pluginTabs("infrastructure").map((t) => ({ value: tabId(t), label: t.label }));

export default function InfrastructureView(props: SectionProps) {
  return <OmixorProvider><Infrastructure {...props} /></OmixorProvider>;
}

function Infrastructure({ focusId, clearFocus }: SectionProps) {
  const TABS = allTabs();
  const [rawTab, setRawTab] = useState<string>(TABS[0]?.value ?? "");
  const tabs = useFeatureTabs(TABS.map((x) => x.value), rawTab, setRawTab, (x) => `infrastructure.${x}`);
  const tab = tabs.shown, setTab = tabs.select;

  // 其他頁跳過來:focusId 是分頁 id(例如 gcp);對不上就清掉
  useEffect(() => {
    if (!focusId) return;
    if (TABS.some((x) => x.value === focusId)) setTab(focusId);
    clearFocus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId]);

  return (
    <div className={layoutClass.page}>
      <div className={"row " + css.header}>
        <div className={"col gap4 " + css.titleCol}>
          <div className="page-title">伺服器與服務</div>
          <div className="muted ellipsis">GCP Cloud Run</div>
        </div>
        <span className="grow" />
        <div className={css.tabs}>
          <Segmented value={tab} onChange={setTab} options={TABS.filter((x) => tabs.on(x.value))} />
        </div>
      </div>
      <div className={layoutClass.page}>
        {tab && <PluginTab section="infrastructure" tab={tab} />}
      </div>
    </div>
  );
}

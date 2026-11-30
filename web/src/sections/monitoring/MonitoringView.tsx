// 監控:分頁由 plugin 登記(目前是網站訪客,見 modules/visitors;Swift 的 MonitoringView)。
// 告警、儀表板、日誌、規則是範例資料,在 samples/monitoring/。
import { useEffect, useState } from "react";
import { Icon } from "../../components/Icon";
import { PageHeader } from "../../components/PageHeader";
import { Segmented } from "../../components/Segmented";
import { layoutClass } from "../../components/Layout";
import type { SectionProps } from "../index";
import { useFeatureTabs } from "../../features";
import { PluginTab } from "../../modules/PluginTab";
import { monitoringTabs } from "./tabs";

export default function MonitoringView({ focusId, clearFocus }: SectionProps) {
  const TABS = monitoringTabs();
  const [rawTab, setRawTab] = useState<string>(TABS[0]?.id ?? "");
  const tabs = useFeatureTabs(TABS.map((x) => x.id), rawTab, setRawTab, (x) => `monitoring.${x}`);
  const tab = tabs.shown, setTab = tabs.select;

  // 從其他頁跳過來:focusId 是分頁 id(例如 visitors);對不上就清掉
  useEffect(() => {
    if (!focusId) return;
    if (TABS.some((x) => x.id === focusId)) setTab(focusId);
    clearFocus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId]);

  return (
    <div className={layoutClass.page}>
      <PageHeader
        title="監控與告警"
        subtitle="網站訪客"
        right={
          <Segmented
            value={tab}
            onChange={setTab}
            options={TABS.filter((t) => tabs.on(t.id)).map((t) => ({ value: t.id, label: <span className="row gap4"><Icon name={t.icon} size={12} />{t.title}</span> }))}
          />
        }
      />
      <div className={layoutClass.page}>
        {tab && <PluginTab section="monitoring" tab={tab} />}
      </div>
    </div>
  );
}

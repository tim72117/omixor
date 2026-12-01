// 監控的範例分頁:告警、儀表板、日誌、規則,以及頁首的告警摘要。復原方式見 ../README.md。
import { useEffect, useState } from "react";
import { useView } from "../sampleStubs";
import { arr, type Alert, type AlertRule, type Dashboard } from "../../models";
import { AlertsTab } from "./AlertsTab";
import { DashboardsTab } from "./DashboardsTab";
import { LogsTab } from "./LogsTab";
import { RulesTab } from "./RulesTab";
import { useTimeRange } from "./timeRange";

export const SAMPLE_MONITORING_TABS = [
  { id: "alerts", title: "告警", icon: "bell.badge" },
  { id: "dashboards", title: "儀表板", icon: "chart.xyaxis.line" },
  { id: "logs", title: "日誌", icon: "text.alignleft" },
  { id: "rules", title: "規則", icon: "list.bullet.rectangle" },
];

export function useSampleMonitoringSubtitle(): string {
  const [alertsRaw] = useView<Alert[]>("alerts");
  const tr = useTimeRange();
  const firing = arr<Alert>(alertsRaw).filter((a) => a.state === "firing");
  const crit = firing.filter((a) => a.severity === "critical").length;
  return firing.length === 0
    ? `目前沒有觸發中的告警 · 時間範圍 ${tr.label}`
    : `${firing.length} 則告警觸發中` + (crit > 0 ? `(${crit} 則 Critical)` : "") + ` · 時間範圍 ${tr.label}`;
}

/** focusId 可能是告警、規則或儀表板的 id(其他頁跳過來時) */
export function SampleMonitoringTab({ tab, setTab, focusId, clearFocus }: { tab: string; setTab: (t: string) => void; focusId?: string; clearFocus: () => void }) {
  const [alertId, setAlertId] = useState<string>();
  const [dashId, setDashId] = useState<string>();
  const [ruleId, setRuleId] = useState<string>();
  const [alertsRaw] = useView<Alert[]>("alerts");
  const [rulesRaw] = useView<AlertRule[]>("alert_rules");
  const [dashRaw] = useView<Dashboard[]>("dashboards");

  useEffect(() => {
    if (!focusId) return;
    if (arr<Alert>(alertsRaw).some((a) => a.id === focusId)) { setTab("alerts"); setAlertId(focusId); }
    else if (arr<AlertRule>(rulesRaw).some((r) => r.id === focusId)) { setTab("rules"); setRuleId(focusId); }
    else if (arr<Dashboard>(dashRaw).some((d) => d.id === focusId)) { setTab("dashboards"); setDashId(focusId); }
    else if (!alertsRaw || !rulesRaw || !dashRaw) return; // 資料還沒讀到,等一下再判斷
    clearFocus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId, alertsRaw, rulesRaw, dashRaw]);

  if (tab === "dashboards") return <DashboardsTab selectedId={dashId} setSelectedId={setDashId} />;
  if (tab === "logs") return <LogsTab />;
  if (tab === "rules") return <RulesTab highlightedId={ruleId} setHighlightedId={setRuleId} />;
  return <AlertsTab selectedId={alertId} setSelectedId={setAlertId} />;
}

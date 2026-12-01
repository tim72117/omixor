// AI 自動化的範例分頁:待核准、自動化流程、執行紀錄、成效,以及頁首的標示。復原方式見 ../README.md。
import { useEffect, useMemo, useState } from "react";
import { useView } from "../sampleStubs";
import { AIBadge } from "../../components/Badge";
import { ErrorText } from "../../components/ErrorText";
import { Pill } from "../../components/Pill";
import { arr, type Approval, type Automation, type AutomationRun } from "../../models";
import { AutoFlows, FlowDetailSheet } from "./AutoFlows";
import { AutoInbox } from "./AutoInbox";
import { AutoInsights } from "./AutoInsights";
import { AutoRuns } from "./AutoRuns";
import { SampleAutoCtx, pendingOf, type SampleAutoData } from "./sampleShared";

export const SAMPLE_AUTO_TABS = [{ id: "inbox", label: "待核准" }, { id: "flows", label: "自動化流程" }, { id: "runs", label: "執行紀錄" }, { id: "insights", label: "成效" }];

function useSampleAutoData() {
  const [autos] = useView<Automation[]>("automations");
  const [runs, runsErr] = useView<AutomationRun[]>("automation_runs");
  const [approvals, approvalsErr] = useView<Approval[]>("approvals");
  const data: SampleAutoData = useMemo(() => ({
    automations: arr(autos), runs: arr(runs), approvals: arr(approvals),
    loaded: autos !== undefined && (runs !== undefined || !!runsErr) && (approvals !== undefined || !!approvalsErr),
  }), [autos, runs, approvals, runsErr, approvalsErr]);
  return { data, runsErr, approvalsErr };
}

/** 頁首右上的數字 */
export function SampleAutoPills() {
  const { data } = useSampleAutoData();
  const pending = pendingOf(data).length;
  const running = data.runs.filter((r) => r.status === "running").length;
  return (
    <div className="row gap8">
      <AIBadge text={`${data.automations.filter((a) => a.enabled).length} 個流程啟用中`} />
      {running > 0 && <Pill text={`${running} 個執行中`} color="blue" icon="arrow.triangle.2.circlepath" />}
      {pending > 0 && <Pill text={`${pending} 件待核准`} color="orange" icon="hand.raised.fill" />}
    </div>
  );
}

/** focusId 可能是核准請求、自動化或執行紀錄的 id(其他頁跳過來時) */
export function SampleAutoTab({ tab, setTab, focusId, clearFocus }: { tab: string; setTab: (t: string) => void; focusId?: string; clearFocus: () => void }) {
  const { data, runsErr, approvalsErr } = useSampleAutoData();
  const [focusApproval, setFocusApproval] = useState<string>();
  const [detail, setDetail] = useState<string>();
  const [selectedRun, setSelectedRun] = useState<string>();
  // 修改後核准時,記住人改過的指令(模型的 action 是唯讀)
  const [edited, setEdited] = useState<Record<string, string>>({});
  const openRun = (id: string) => { setSelectedRun(id); setTab("runs"); };

  const open = (id: string): boolean => {
    if (data.approvals.some((a) => a.id === id)) { setFocusApproval(id); setTab("inbox"); return true; }
    if (data.automations.some((a) => a.id === id)) { setTab("flows"); setDetail(id); return true; }
    if (data.runs.some((r) => r.id === id)) { openRun(id); return true; }
    return false;
  };
  useEffect(() => {
    if (!focusId) return;
    if (open(focusId) || data.loaded) clearFocus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId, data.loaded]);

  return (
    <SampleAutoCtx.Provider value={data}>
      {runsErr && <ErrorText>讀不到執行紀錄:{runsErr}</ErrorText>}
      {approvalsErr && <ErrorText>讀不到核准請求:{approvalsErr}</ErrorText>}
      {tab === "flows" ? <AutoFlows openDetail={setDetail} />
        : tab === "runs" ? <AutoRuns selection={selectedRun} setSelection={setSelectedRun} openApproval={(id) => { setFocusApproval(id); setTab("inbox"); }} openAutomation={setDetail} />
        : tab === "insights" ? <AutoInsights openAutomation={setDetail} />
        : <AutoInbox focusId={focusApproval} clearFocus={() => setFocusApproval(undefined)} edited={edited} setEdited={setEdited} openAutomation={setDetail} openRun={openRun} />}
      <FlowDetailSheet id={detail} onClose={() => setDetail(undefined)} navigate={(target) => { setDetail(undefined); open(target); }} />
    </SampleAutoCtx.Provider>
  );
}

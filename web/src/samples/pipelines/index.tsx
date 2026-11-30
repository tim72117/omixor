// CI/CD 的範例分頁:執行紀錄、部署、環境,以及頁首的數字。復原方式見 ../README.md。
// 掛回去時放在 PipelinesView 的 OmixorProvider 裡面。
import { useEffect, useState } from "react";
import { Pill } from "../../components/Pill";
import { now, t } from "../../lib/format";
import { useList } from "../../lib/hooks";
import type { Deployment, PipelineRun } from "../../models";
import { PipeDeploymentsTab } from "./PipeDeploymentsTab";
import { PipeEnvironmentsTab } from "./PipeEnvironmentsTab";
import { PipeRunsTab } from "./PipeRunsTab";
import { runIsActive } from "./pipeShared";

export const SAMPLE_PIPELINE_TABS = [{ value: "runs", label: "執行紀錄" }, { value: "deployments", label: "部署" }, { value: "environments", label: "環境" }];

/** 頁首右上的「執行中、待核准、失敗」 */
export function SamplePipelinePills() {
  const [runs] = useList<PipelineRun>("pipeline_runs");
  const [deps] = useList<Deployment>("deployments");
  const running = runs.filter(runIsActive).length;
  const waiting = runs.filter((r) => r.status === "waitingApproval").length + deps.filter((d) => d.status === "waitingApproval").length;
  const failed = runs.filter((r) => r.status === "failed" && t(r.startedAt) > now() - 86400000).length;
  return (
    <div className="row gap6">
      {running > 0 && <Pill text={`執行中 ${running}`} color="blue" icon="arrow.triangle.2.circlepath" />}
      {waiting > 0 && <Pill text={`待核准 ${waiting}`} color="purple" icon="hand.raised.fill" />}
      {failed > 0 && <Pill text={`24 小時內失敗 ${failed}`} color="red" icon="xmark.circle.fill" />}
    </div>
  );
}

/** focusId 可能是 run 編號或部署 id(其他頁跳過來時) */
export function SamplePipelineTab({ tab, setTab, focusId, clearFocus }: { tab: string; setTab: (t: string) => void; focusId?: string; clearFocus: () => void }) {
  const [selectedRunId, setSelectedRunId] = useState<number>();
  const [highlight, setHighlight] = useState<string>();
  const [runs, , runsReady] = useList<PipelineRun>("pipeline_runs");
  const [deps, , depsReady] = useList<Deployment>("deployments");

  useEffect(() => {
    if (!focusId || !runsReady || !depsReady) return;
    const digits = focusId.replace(/^[#run\- ]+|[#run\- ]+$/g, "");
    const n = Number(digits);
    if (digits && Number.isInteger(n) && runs.some((r) => r.id === n)) { setTab("runs"); setSelectedRunId(n); clearFocus(); }
    else if (deps.some((d) => d.id === focusId)) { setTab("deployments"); setHighlight(focusId); clearFocus(); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId, runsReady, depsReady]);

  if (tab === "deployments") return <PipeDeploymentsTab highlight={highlight} setHighlight={setHighlight} />;
  if (tab === "environments") return <PipeEnvironmentsTab openDeployments={(id) => { setHighlight(id); setTab("deployments"); }} />;
  return <PipeRunsTab selected={selectedRunId} setSelected={setSelectedRunId} />;
}

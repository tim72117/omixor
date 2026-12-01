// 設定 › AI 治理的「核准」區塊:等待核准的件數與入口(view approvals,範例資料)。原本在 sections/settings/SettingsAI.tsx。
import { useView } from "../sampleStubs";
import { canGo } from "../../features";
import { go } from "../../lib/nav";
import { arr, type Approval } from "../../models";
import { Row, Section } from "../../sections/settings/form";

export function AiApprovals() {
  const [apvRaw] = useView<Approval[]>("approvals");
  const pending = arr<Approval>(apvRaw).filter((a) => a.state === "pending").length;
  if (!canGo("automation")) return null;
  return (
    <Section header="核准" icon="checkmark.seal">
      <Row label="等待核准"><button className="btn link" disabled={!pending} onClick={() => go("automation")}>{pending} 項,前往處理</button></Row>
    </Section>
  );
}

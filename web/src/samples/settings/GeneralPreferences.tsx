// 設定 › 一般裡只存在這個瀏覽器(localStorage)、沒有程式讀取的選項,以及只影響範例畫面的預設環境與時間範圍。
// 原本在 sections/settings/SettingsView.tsx 的 General。復原方式見 ../README.md。
import { action, useView } from "../sampleStubs";
import { Switch } from "../../components/Switch";
import { useFeatures } from "../../features";
import { useStored } from "../../lib/hooks";
import { Row, Section } from "../../sections/settings/form";
import type { Nav } from "../../types";
import { useAssistantVisible } from "../assistant/store";

export function GeneralPreferences() {
  const [nav] = useView<Nav>("nav");
  const [showAssistant, setShowAssistant] = useAssistantVisible();
  const assistantOn = useFeatures().enabled("assistant"); // AI 助理是實驗功能:系統設定關掉時不顯示這個開關
  const [refresh, setRefresh] = useStored("omixor.settings.refreshSeconds", 15);
  const [pause, setPause] = useStored("omixor.settings.pauseInBackground", true);
  const [tz, setTz] = useStored("omixor.settings.timezone", "Asia/Taipei");
  const [h24, setH24] = useStored("omixor.settings.use24h", true);
  const reset = () => {
    if (!window.confirm("還原所有本機設定?\n主題、更新頻率等設定會回到預設值。")) return;
    Object.keys(localStorage).filter((k) => k.startsWith("omixor.settings.")).forEach((k) => localStorage.removeItem(k));
    location.reload();
  };
  return (
    <>
      {assistantOn && (
        <Section header="AI 助理">
          <Row label="顯示 AI 助理面板"><Switch on={showAssistant} onChange={setShowAssistant} /></Row>
        </Section>
      )}
      <Section header="資料更新" footer="更新越頻繁,圖表越即時,但會向監控服務送出較多查詢。">
        <Row label="自動更新頻率">
          <select className="select" value={refresh} onChange={(e) => setRefresh(+e.target.value)}>
            {[[5, "每 5 秒"], [15, "每 15 秒"], [30, "每 30 秒"], [60, "每分鐘"], [0, "手動"]].map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          </select>
        </Row>
        <Row label="視窗不在前景時暫停更新"><Switch on={pause} onChange={setPause} /></Row>
      </Section>
      <Section header="預設檢視">
        <Row label="環境">
          <select className="select" value={nav?.env ?? "production"} onChange={(e) => action("navigate", { section: "settings", env: e.target.value })}>
            <option value="production">Production</option><option value="staging">Staging</option><option value="development">Development</option>
          </select>
        </Row>
        <Row label="時間範圍">
          <select className="select" value={nav?.timeRange ?? "24h"} onChange={(e) => action("navigate", { section: "settings", timeRange: e.target.value })}>
            {[["1h", "1 小時"], ["6h", "6 小時"], ["24h", "24 小時"], ["7d", "7 天"], ["30d", "30 天"]].map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          </select>
        </Row>
      </Section>
      <Section header="地區與格式">
        <Row label="時區">
          <select className="select" value={tz} onChange={(e) => setTz(e.target.value)}>
            {[["Asia/Taipei", "台北(UTC+8)"], ["UTC", "UTC"], ["Asia/Tokyo", "東京(UTC+9)"], ["America/Los_Angeles", "洛杉磯"]].map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          </select>
        </Row>
        <Row label="使用 24 小時制"><Switch on={h24} onChange={setH24} /></Row>
      </Section>
      <Section footer="只會清除這個瀏覽器上的偏好設定,不影響整合、團隊與自動化設定。">
        <Row><button className="btn danger" onClick={reset}>還原所有本機設定…</button></Row>
      </Section>
    </>
  );
}

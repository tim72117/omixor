// 工具列的環境與時間範圍選擇(原本在 App.tsx):只有範例畫面讀這兩個值(view nav 的 env、timeRange)。復原方式見 ../README.md。
import { action, useView } from "../sampleStubs";
import { Segmented } from "../../components/Segmented";
import type { Nav } from "../../types";

/** 會讀環境的頁面(原本另有總覽 "overview") */
const ENV_SECTIONS = ["overview", "pipelines", "infrastructure"];
/** 會讀時間範圍的頁面 */
const RANGE_SECTIONS = ["overview", "infrastructure", "monitoring"];

export function EnvRangeToolbar({ section, focusId }: { section: string; focusId?: string }) {
  const [nav] = useView<Nav>("nav");
  return (
    <>
      {ENV_SECTIONS.includes(section) && <Segmented
        value={nav?.env ?? "production"}
        options={[{ value: "production", label: "Production" }, { value: "staging", label: "Staging" }, { value: "development", label: "Development" }]}
        onChange={(v) => action("navigate", { section, focusId: focusId ?? "", env: v })}
      />}
      {RANGE_SECTIONS.includes(section) && <select className="select" value={nav?.timeRange ?? "24h"} onChange={(e) => action("navigate", { section, focusId: focusId ?? "", timeRange: e.target.value })}>
        <option value="1h">1 小時</option>
        <option value="6h">6 小時</option>
        <option value="24h">24 小時</option>
        <option value="7d">7 天</option>
        <option value="30d">30 天</option>
      </select>}
    </>
  );
}

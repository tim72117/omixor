// 側邊欄徽章:{ 頁面 id: 數字 },各頁面各自算;某一頁(例如組織關掉那個功能)讀不到不影響其他頁。
import { agentBadges } from "./agents.ts";
import { channelBadges } from "./channels.ts";
import { incidentBadges } from "./incidents.ts";
import { developmentBadges } from "./issues.ts";
import { listQuery } from "./query.ts";

export async function badges(): Promise<Record<string, number>> {
  const parts = await Promise.all([developmentBadges, channelBadges, incidentBadges, agentBadges].map((f) => f().catch((): Record<string, number> => ({}))));
  return Object.assign({}, ...parts);
}
export const badgesQuery = listQuery("badges", badges);

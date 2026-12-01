// 動態牆 → 核心 REST /api/orgs/{org}/activity。看得到哪些由伺服器判斷。
import type { ActorView } from "../types.ts";
import { get } from "./client.ts";
import { query } from "./args.ts";
import { paramQuery } from "./query.ts";

export type ActivityItem = {
  id: number; at: string; actor?: ActorView; action: string;
  section: string; icon: string; text: string; ref?: string;
};
export type ActivityPage = { items: ActivityItem[]; next?: number };

export async function activityPage(page: { before?: number; limit: number }): Promise<ActivityPage> {
  const r = await get("/activity" + query(page, ["before", "limit"]));
  return { ...r, items: r?.items ?? [] };
}
export const activityQuery = paramQuery("activity", activityPage);

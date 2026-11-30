// 動態牆(action activity_history)→ 核心 REST /api/orgs/{org}/activity。給 adapter.ts 用。看得到哪些由伺服器判斷。
import type { Call } from "./adapter.ts";
import { query, type Args } from "./args.ts";

/** 不認得的名稱回 undefined */
export async function activityTool(call: Call, name: string, args: Args): Promise<unknown> {
  if (name !== "activity_history") return undefined;
  const page = await call.get("/activity" + query(args, ["before", "limit"]));
  return { ...page, items: page?.items ?? [] };
}

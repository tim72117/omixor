// 組織鏈(view org_chain、action chain_save)→ 核心 REST /api/orgs/{org}/chain。給 adapter.ts 用。
// 讀:組織成員;寫:整份取代,要組織管理員(核心 needOrgAdmin,節點不存在、自環、重複、循環回 400)。
// 不提供依鏈委派(agent-tasks/delegate):那是角色憑證用的,瀏覽器登入不開放。
import type { Call } from "./adapter.ts";
import { pick, type Args } from "./args.ts";
import { orgMembers } from "./members.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES) */
export const CHAIN_WRITES = ["chain_save"];

const chain = (c: any) => ({ ...c, edges: c?.edges ?? [] });

/** view org_chain:鏈、組織成員(user 節點的候選)、能不能修改。不認得的名稱回 undefined */
export async function chainView(call: Call, name: string): Promise<unknown> {
  if (name !== "org_chain") return undefined;
  const [c, members, canEdit] = await Promise.all([call.get("/chain"), orgMembers(call), call.isAdmin()]);
  return { org: await call.orgId(), canEdit, chain: chain(c), members };
}

/** 不認得的名稱回 undefined */
export async function chainTool(call: Call, name: string, args: Args): Promise<unknown> {
  if (name !== "chain_save") return undefined;
  // 畫面的邊帶著 fromActor、toActor 等顯示用欄位,只送 from、to、label
  const edges = ((args.edges ?? []) as Args[]).map((e) => pick(e, ["from", "to", "label"]));
  return chain(await call.post("/chain", { edges }));
}

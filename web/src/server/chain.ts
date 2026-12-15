// 組織鏈 → 核心 REST /api/orgs/{org}/chain。
// 讀:組織成員;寫:整份取代,要組織管理員(核心 needOrgAdmin,節點不存在、自環、重複、循環回 400)。
// 不提供依鏈委派(agent-tasks/delegate):那是角色憑證用的,瀏覽器登入不開放。
import type { ChainEdge, OrgChain, OrgChainView } from "../models/domain.ts";
import { changed, client, get, post } from "./client.ts";
import { pick } from "./args.ts";
import { listQuery } from "./query.ts";
import { toMembers } from "./members.ts";

const chain = (c: any): OrgChain => ({ ...c, edges: c?.edges ?? [] });

export const getChain = async (): Promise<OrgChain> => chain(await get("/chain"));

/** 鏈、組織成員(user 節點的候選)、能不能修改 */
export async function chainOverview(): Promise<OrgChainView> {
  const c = client();
  const [raw, actors, canEdit] = await Promise.all([get("/chain"), get("/actors?kind=user"), c.isAdmin()]);
  return { org: await c.orgId(), canEdit, chain: chain(raw), members: toMembers(actors) };
}
export const chainQuery = listQuery("org_chain", chainOverview);

/** 畫面的邊帶著 fromActor、toActor 等顯示用欄位,只送 from、to、label */
export const saveChain = (edges: ChainEdge[]) =>
  changed(post("/chain", { edges: edges.map((e) => pick(e, ["from", "to", "label"])) }).then(chain));

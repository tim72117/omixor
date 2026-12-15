// 組織鏈草稿的存檔(AutoChain;contract/chainModel.test.ts)。
// 核心是整份取代、沒有版本號,所以存檔前重讀一次,和草稿起點不同就不寫。
import { getChain, saveChain } from "../../server/chain.ts";
import type { ChainEdge } from "../../models/domain.ts";

export const CHAIN_CHANGED = "組織鏈在你編輯期間被別人改過了,所以沒有存檔。你的草稿還在;要看最新內容請按「還原」(會丟掉草稿),再重新修改。";

/** 邊的集合一樣(順序、顯示用欄位不算) */
export function sameEdges(a: ChainEdge[], b: ChainEdge[]): boolean {
  const key = (edges: ChainEdge[]) => JSON.stringify(edges.map((e) => JSON.stringify([e.from, e.to, e.label])).sort());
  return key(a) === key(b);
}

/** base 是開始改草稿時看到的邊 */
export async function saveChainFrom(base: ChainEdge[], draft: ChainEdge[]) {
  if (!sameEdges(base, (await getChain()).edges)) throw new Error(CHAIN_CHANGED);
  return saveChain(draft);
}

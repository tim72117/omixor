// 目前使用者的能力:伺服器宣告支援的功能代號(GET /api/version)。接受 Issue、撤回與重新開啟待決定的按鈕看它。
import type { Account } from "../auth/account.ts";
import { client } from "./client.ts";
import { listQuery } from "./query.ts";

export async function account(): Promise<Account> {
  const v = await client().http.get("/api/version");
  return { self: client().self(), features: [...(v?.features ?? []), "issue_decision_withdraw", "issue_decision_reopen"] };
}
export const accountQuery = listQuery("account", account);

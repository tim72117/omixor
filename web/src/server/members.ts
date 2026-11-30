// 組織成員清單(核心 /actors 的使用者)→ 畫面的成員 {email, name, role}。頻道與組織鏈共用。給各頁面的轉換用。
import type { Call } from "./adapter.ts";
import { pick, type Args } from "./args.ts";

/** 角色欄位沒有資料(核心的 actors 不帶組織角色) */
export function toMembers(actors: unknown): { email: string; name: string; role: string }[] {
  return ((actors ?? []) as any[]).map((a) => ({ email: a.handle, name: a.name || a.handle, role: "" }));
}

/** 組織的使用者(核心 GET /actors?kind=user) */
export async function orgMembers(call: Call) {
  return toMembers(await call.get("/actors?kind=user"));
}

/** 會改資料的名稱(adapter.ts 的 WRITES) */
export const MEMBER_WRITES = ["member_save", "member_remove"];

/**
 * view members(設定 › 成員):組織成員與角色。讀:成員;新增、改角色、移除要組織管理員(核心判斷)。
 * 加入的 email 必須已經是伺服器的使用者(新使用者只有伺服器管理員能建,核心的 403 句子照顯示)。讀不到放進 error,不整個失敗
 */
export async function membersView(call: Call) {
  const [org, canEdit] = await Promise.all([call.orgId(), call.isAdmin()]);
  try {
    return { org, canEdit, members: (await call.get("/members")) ?? [] };
  } catch (e) {
    return { org, canEdit, members: [], error: String((e as any)?.message ?? e) };
  }
}

/** 不認得的名稱回 undefined */
export async function memberTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "member_save": return call.post("/members", pick(args, ["email", "role"]));
    case "member_remove": return call.post("/members/remove", pick(args, ["email"]));
  }
  return undefined;
}

// 組織成員與人員(核心 /members、/actors)。成員清單讀:成員;新增、改角色、移除要組織管理員(核心判斷)。
// 加入的 email 必須已經是伺服器的使用者(新使用者只有伺服器管理員能建,核心的 403 句子照顯示)。
import type { Person } from "../models/domain.ts";
import { changed, client, get, post } from "./client.ts";
import { listQuery } from "./query.ts";

/** 角色欄位沒有資料(核心的 actors 不帶組織角色)。頻道與組織鏈共用 */
export function toMembers(actors: unknown): { email: string; name: string; role: string }[] {
  return ((actors ?? []) as any[]).map((a) => ({ email: a.handle, name: a.name || a.handle, role: "" }));
}

export type Member = { org: string; userId: string; email: string; name: string; role: string; addedAt: string };
export type MembersView = { org: string; canEdit: boolean; members: Member[]; error?: string };

/** 設定 › 成員;canEdit(我是不是組織管理員,只決定畫面顯示)別的畫面也用。讀不到清單放進 error,不整個失敗 */
export async function orgMembers(): Promise<MembersView> {
  const [org, canEdit] = await Promise.all([client().orgId(), client().isAdmin()]);
  try {
    return { org, canEdit, members: (await get("/members")) ?? [] };
  } catch (e) {
    return { org, canEdit, members: [], error: String((e as any)?.message ?? e) };
  }
}
export const membersQuery = listQuery("members", orgMembers);

/** 新增成員或改角色 */
export const saveMember = (email: string, role: string) => changed(post("/members", { email, role }));
export const removeMember = (email: string) => changed(post("/members/remove", { email }));

/** 頭像底色:由帳號算出固定的顏色 */
const colorOf = (s: string) => [0x3b82f6, 0x10b981, 0xf59e0b, 0x8b5cf6, 0xef4444, 0x14b8a6][[...s].reduce((n, c) => n + c.charCodeAt(0), 0) % 6];

/** 名稱目錄的人員:組織裡出現過的使用者(包括停用的,舊資料才有名字) */
export async function listPeople(): Promise<Person[]> {
  const l: any[] = (await get("/actors?kind=user&status=all")) ?? [];
  return l.map((a) => ({ id: a.handle, name: a.name || a.handle, role: "", colorHex: colorOf(a.handle) }));
}
export const peopleQuery = listQuery("people", listPeople);

// 組織:清單與目前組織、建立與外觀修改(核心 GET / POST /api/orgs、PUT /api/orgs/{org})。
// 建立:只有伺服器管理員(核心判斷;畫面靠 status 的 serverAdmin 決定顯示與否);外觀(名稱、圖示、顏色、備註):該組織的管理員(核心判斷)。
// 沒有的:刪除組織(瀏覽器一律不開,只能用 CLI)。
import type { Organization, OrgIndex } from "../models/domain.ts";
import { ApiError } from "../lib/http.ts";
import { changed, client, postRoot, putRoot } from "./client.ts";
import { pick, seg } from "./args.ts";
import { listQuery } from "./query.ts";

/** 組織清單與這個分頁的目前組織;選的組織不能用了(被移出、刪除):換一個並重新載入,不留它的快取 */
export async function orgIndex(): Promise<OrgIndex> {
  const c = client();
  const list = await c.orgList();
  const selected = c.selection.selected();
  const usable = list.some((o) => o.id === selected);
  if (selected && !usable) {
    c.selection.select(list[0]?.id ?? "");
    c.selection.reload();
  }
  const current = usable ? selected : (list[0]?.id ?? "");
  return { current, orgs: list.map((o) => ({ ...o, symbol: o.symbol || "building.2", color: o.color || "blue" }) as Organization) };
}
export const orgsQuery = listQuery("orgs", orgIndex);

/** 組織 id 只能用英數字、- 與 _(核心 ValidOrgID);由名稱產生:英數字小寫、其他換成 -;全是中文等沒得用時回空字串 */
export function slugOf(name: string): string {
  return name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40).replace(/-+$/g, "");
}

const suffix = () => Math.random().toString(36).slice(2, 6).padEnd(4, "0");

export type OrgLook = { name?: string; symbol?: string; color?: string; note?: string };
const LOOK = ["name", "symbol", "color", "note"];

/** 沒有可用名稱時的前綴;id 撞到(409)就加隨機尾巴再試,最多 3 次 */
async function postOrg(input: OrgLook): Promise<Organization> {
  const name = String(input.name ?? "").trim();
  if (!name) throw new ApiError("要給組織名稱", 400);
  const base = slugOf(name) || "org";
  const body = { ...pick(input, LOOK), name };
  let id = slugOf(name) || `org-${suffix()}`;
  for (let tries = 0; ; tries++) {
    try {
      return await postRoot<Organization>("/api/orgs", { id, ...body });
    } catch (e) {
      if ((e as ApiError)?.status !== 409 || tries >= 3) throw e;
      id = `${base}-${suffix()}`;
    }
  }
}

export const createOrg = (input: OrgLook) => changed(postOrg(input));

/** 只送四個外觀欄位:id 在網址、建立時間等結構欄位不送(核心對組織管理員也會拒絕) */
export const updateOrg = (id: string, change: OrgLook) => changed(putRoot(`/api/orgs/${seg(id)}`, pick(change, LOOK)));

// 組織的建立與外觀修改(action org_create、org_update)→ 核心 REST POST /api/orgs、PUT /api/orgs/{org}。給 adapter.ts 用。
// 建立:只有伺服器管理員(核心判斷;畫面靠 status 的 serverAdmin 決定顯示與否);外觀(名稱、圖示、顏色、備註):該組織的管理員(核心判斷)。
// 沒有的:org_delete(瀏覽器一律不開,只能用 CLI)、
// 建立時複製目前組織的設定(template=copyCurrent;server 用組織範本)。
import { ApiError } from "../lib/http.ts";
import type { Call } from "./adapter.ts";
import { pick, seg, type Args } from "./args.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES) */
export const ORG_WRITES = ["org_create", "org_update"];

/** 組織 id 只能用英數字、- 與 _(核心 ValidOrgID);由名稱產生:英數字小寫、其他換成 -;全是中文等沒得用時回空字串 */
export function slugOf(name: string): string {
  return name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40).replace(/-+$/g, "");
}

const suffix = () => Math.random().toString(36).slice(2, 6).padEnd(4, "0");

/** 沒有可用名稱時的前綴;id 撞到(409)就加隨機尾巴再試,最多 3 次 */
export async function createOrg(call: Call, args: Args): Promise<unknown> {
  const name = String(args.name ?? "").trim();
  if (!name) throw new ApiError("要給組織名稱", 400);
  if (args.template === "copyCurrent") throw new ApiError("這台伺服器不支援複製目前組織的設定,請選全新空白", 400);
  const base = slugOf(name) || "org";
  const body = { name, ...pick(args, ["symbol", "color", "note"]) };
  let id = slugOf(name) || `org-${suffix()}`;
  for (let tries = 0; ; tries++) {
    try {
      return await call.http.post("/api/orgs", { id, ...body });
    } catch (e) {
      if ((e as ApiError)?.status !== 409 || tries >= 3) throw e;
      id = `${base}-${suffix()}`;
    }
  }
}

/** 不認得的名稱回 undefined */
export async function orgTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "org_create": return createOrg(call, args);
    case "org_update": {
      const id = String(args.id ?? "");
      if (!id) throw new ApiError("要給組織 id", 400);
      // 只送四個外觀欄位:id 在網址、建立時間等結構欄位不送(核心對組織管理員也會拒絕)
      return call.http.put(`/api/orgs/${seg(id)}`, pick(args, ["name", "symbol", "color", "note"]));
    }
  }
  return undefined;
}

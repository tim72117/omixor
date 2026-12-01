// plugin office 的資料:3D 辦公室的入口網址(只有後端有辦公室外掛、而且找得到 office3d 時才有)。
// 後端的辦公室外掛只編進本機發行(omixor-local);雲端 server 沒有它,路由不存在(403/404)→ 這裡一律當作不可用,畫面不顯示入口。
// 判斷用 GET /api/orgs/{org}/office/state(成員、網頁登入開放):available 為 true 才算(找不到 office3d 資料夾時後端回 200 但 available 是 false)。
import { client, get } from "../../server/client.ts";
import { listQuery } from "../../server/query.ts";

export type OfficeLink = { available: boolean; url: string };

const NONE: OfficeLink = { available: false, url: "" };

/** 這個組織的檢視器網址(後端提供的靜態頁,用同一個登入 cookie) */
export const viewerUrl = (org: string) => `/api/orgs/${encodeURIComponent(org)}/office/files/viewer/`;

export async function officeLink(): Promise<OfficeLink> {
  try {
    const org = await client().orgId();
    const st = await get("/office/state");
    return st && st.available === true ? { available: true, url: viewerUrl(org) } : NONE;
  } catch {
    return NONE; // 沒有這個外掛、不是成員、讀不到:不顯示入口,也不跳錯誤
  }
}
export const officeLinkQuery = listQuery("officeLink", officeLink);

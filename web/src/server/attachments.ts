// 圖片附件 → 核心 REST /api/orgs/{org}/attachments。不是畫面資料,上傳後不用重讀。畫面用 api.ts 的 uploadImage。
import { post } from "./client.ts";

/** data:base64(不含 data: 前綴);回傳內文裡存的網址 */
export async function uploadAttachment(data: string): Promise<string> {
  const r = await post<{ id: string }>("/attachments", { data });
  return "/api/attachments/" + r.id;
}

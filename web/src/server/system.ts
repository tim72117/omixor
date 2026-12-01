// 功能開關 → 核心 REST /api/orgs/{org}/system 與 /api/system/features。
// 組織層:成員讀、組織管理員改(核心判斷:沒登記的 key、關必要功能、系統層沒開放的功能回 400)。
// 系統層(整台伺服器):只有伺服器管理員的能力清單有「系統」頁,server 欄位也只有這時才讀。
import type { ServerView, SystemView } from "../features.ts";
import { ApiError } from "../lib/http.ts";
import { changed, client, get, getRoot, post, postRoot } from "./client.ts";
import { pick } from "./args.ts";
import { listQuery } from "./query.ts";
import { backendHas } from "./scope.ts";

const SERVER_FEATURES = "/api/system/features";

/** 系統層(系統頁);讀不到放進 error,不影響組織層。沒有「系統」頁的人不讀(伺服器會擋) */
async function serverFeatures(): Promise<ServerView | undefined> {
  if (!backendHas("system")) return undefined;
  try {
    const v = await getRoot(SERVER_FEATURES);
    return { ...v, features: v?.features ?? [], canEdit: !!v?.canEdit, source: "core", error: "" };
  } catch (e) {
    return { features: [], saved: false, canEdit: false, source: "fallback", error: String((e as any)?.message ?? e) };
  }
}

/** 這台編進來的選用模組 id(核心 GET /api/modules;瀏覽器 session 由 server/webroutes.go 開放,唯讀)。功能開關靠它判斷 plugin 的分頁有沒有後端 */
const mountedModules = async (): Promise<string[]> => ((await getRoot("/api/modules")) ?? []).map((m: { id: string }) => m.id);

/** 核心的組織層功能清單,補上畫面用的欄位(canEdit 由核心判斷) */
export async function systemView(): Promise<SystemView> {
  const [org, v, server, modules] = await Promise.all([client().orgId(), get("/system"), serverFeatures(), mountedModules()]);
  return { ...v, org, server, canEdit: !!v?.canEdit, source: "core", error: "", modules };
}
export const systemQuery = listQuery("system", systemView);

/** features:改開關;reset:改回預設 */
export type FeatureChange = { features?: Record<string, boolean>; reset?: string[] };
const change = (c: FeatureChange) => pick(c, ["features", "reset"]);

async function postOrgFeatures(org: string, c: FeatureChange): Promise<SystemView> {
  // 畫面顯示的組織和目前不同(別的分頁剛換組織)就拒絕,不會改到別的組織
  if (org && org !== (await client().orgId())) throw new ApiError("目前的組織已經換了,請重新整理再改", 409);
  await post("/system", change(c));
  return systemView();
}
/** 組織層;org = 畫面顯示的組織。存好後回傳最新的內容(畫面直接換上) */
export const saveOrgFeatures = (org: string, c: FeatureChange) => changed(postOrgFeatures(org, c));

/** 系統層(伺服器管理員) */
export const saveServerFeatures = (c: FeatureChange) => changed(postRoot(SERVER_FEATURES, change(c)).then(systemView));

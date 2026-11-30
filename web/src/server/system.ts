// 功能開關(view system、action system_save、server_features_save、system_reload)→ 核心 REST /api/orgs/{org}/system 與 /api/system/features。
// 給 adapter.ts 用。組織層:成員讀、組織管理員改(核心判斷:沒登記的 key、關必要功能、系統層沒開放的功能回 400)。
// 系統層(整台伺服器):只有伺服器管理員的能力清單有「系統」頁,view 的 server 欄位也只有這時才讀。
import { ApiError } from "../lib/http.ts";
import type { Call } from "./adapter.ts";
import { backendHas } from "./scope.ts";
import { pick, type Args } from "./args.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES;system_reload 只是重讀) */
export const SYSTEM_WRITES = ["system_save", "server_features_save"];

const SERVER_FEATURES = "/api/system/features";

/** 系統層(系統頁);讀不到放進 error,不影響組織層。沒有「系統」頁的人不讀(伺服器會擋) */
async function serverFeatures(call: Call) {
  if (!backendHas("system")) return undefined;
  try {
    const v = (await call.http.get(SERVER_FEATURES))?.result;
    return { ...v, features: v?.features ?? [], canEdit: !!v?.canEdit, source: "core", error: "" };
  } catch (e) {
    return { features: [], saved: false, canEdit: false, source: "fallback", error: String((e as any)?.message ?? e) };
  }
}

/** 這台編進來的選用模組 id(核心 GET /api/modules;瀏覽器 session 由 server/webroutes.go 開放,唯讀)。功能開關靠它判斷 plugin 的分頁有沒有後端 */
const mountedModules = async (call: Call): Promise<string[]> => ((await call.http.get("/api/modules"))?.result ?? []).map((m: { id: string }) => m.id);

/** view system:核心的組織層功能清單,補上畫面用的欄位(canEdit 由核心判斷) */
export async function systemView(call: Call) {
  const [org, v, server, modules] = await Promise.all([call.orgId(), call.get("/system"), serverFeatures(call), mountedModules(call)]);
  return { ...v, org, server, canEdit: !!v?.canEdit, source: "core", error: "", notice: { seq: 0, text: "" }, alwaysOn: [], modules };
}

/** 不認得的名稱回 undefined。存好後回傳最新的 view(畫面直接換上) */
export async function systemTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "system_reload": return systemView(call);
    case "server_features_save": {
      await call.http.post(SERVER_FEATURES, pick(args, ["features", "reset"]));
      return systemView(call);
    }
    case "system_save": {
      // 畫面顯示的組織和目前不同(別的分頁剛換組織)就拒絕,不會改到別的組織
      if (args.org && args.org !== (await call.orgId())) throw new ApiError("目前的組織已經換了,請重新整理再改", 409);
      await call.post("/system", pick(args, ["features", "reset"]));
      return systemView(call);
    }
  }
  return undefined;
}

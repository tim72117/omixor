// 圖表渲染(action diagram_svg、舊的 wireframe_svg)→ 核心 REST POST /api/orgs/{org}/diagram/render。給 adapter.ts 用。
// 純渲染、不存資料,所以不是寫入(不用重讀畫面);回應形狀和 console 的 action 一樣:{svg, width, height, warnings} 或 {error}。
import type { Call } from "./adapter.ts";
import type { Args } from "./args.ts";

/** 不認得的名稱回 undefined */
export async function diagramTool(call: Call, name: string, args: Args): Promise<unknown> {
  if (name !== "diagram_svg" && name !== "wireframe_svg") return undefined;
  // 舊的 wireframe_svg 只有 spec
  const kind = name === "wireframe_svg" ? "wireframe" : args.kind;
  return call.post("/diagram/render", { kind, spec: args.spec });
}

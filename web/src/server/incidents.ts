// 事件(view incidents、incident_*)→ 核心 REST /api/orgs/{org}/incidents。給 adapter.ts 用。
// 告警、服務、值班、後續工作項目沒有後端(清單是空的);事件的執行者是呼叫者本人(核心判斷)。
import type { Call } from "./adapter.ts";
import { pick, seg, type Args } from "./args.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES) */
export const INCIDENT_WRITES = ["incident_declare", "incident_update", "incident_note"];

const incident = (i: any) => ({ ...i, services: i?.services ?? [], timeline: i?.timeline ?? [], followUps: i?.followUps ?? [] });
const incidents = async (call: Call) => ((await call.get("/incidents")) ?? []).map(incident);

/** 側邊欄的數字:還沒解決的事件數(沒有是空的) */
export async function incidentBadges(call: Call): Promise<Record<string, number>> {
  const n = (await incidents(call)).filter((i: any) => i.status !== "resolved").length;
  return n ? { incidents: n } : {};
}

/** view incidents。不認得的名稱回 undefined */
export async function incidentsView(call: Call, name: string): Promise<unknown> {
  return name === "incidents" ? incidents(call) : undefined;
}

/** 不認得的名稱回 undefined */
export async function incidentTool(call: Call, name: string, args: Args): Promise<unknown> {
  const update = async (id: unknown, patch: Args) => incident(await call.post(`/incidents/${seg(id)}`, patch));
  switch (name) {
    case "incident_declare": return incident(await call.post("/incidents", pick(args, ["title", "sev", "impact", "commander", "services"])));
    case "incident_update": return update(args.incident_id, pick(args, ["status", "note", "finding", "impact", ["ai_summary", "aiSummary"]]));
    case "incident_note": return update(args.id, pick(args, [["text", "note"]]));
  }
  return undefined;
}

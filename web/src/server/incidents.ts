// 事件 → 核心 REST /api/orgs/{org}/incidents。事件的執行者是呼叫者本人(核心判斷)。告警、服務清單、值班、後續工作項目沒有後端(事件上的服務只是字串)。
import type { Incident, IncidentStatus } from "../models/domain.ts";
import { changed, get, post } from "./client.ts";
import { pick, seg } from "./args.ts";
import { listQuery } from "./query.ts";

const incident = (i: any): Incident => ({ ...i, services: i?.services ?? [], timeline: i?.timeline ?? [], followUps: i?.followUps ?? [] });

export const listIncidents = async (): Promise<Incident[]> => ((await get("/incidents")) ?? []).map(incident);
export const incidentsQuery = listQuery("incidents", listIncidents);

/** 側邊欄的數字:還沒解決的事件數(沒有是空的) */
export async function incidentBadges(): Promise<Record<string, number>> {
  const n = (await listIncidents()).filter((i) => i.status !== "resolved").length;
  return n ? { incidents: n } : {};
}

export type NewIncident = { title: string; sev: number; impact: string; commander: string; services?: string[] };
export const declareIncident = (input: NewIncident) =>
  changed(post("/incidents", pick(input, ["title", "sev", "impact", "commander", "services"])).then(incident));

export type IncidentChange = { status?: IncidentStatus; note?: string; finding?: string; impact?: string; aiSummary?: string };
export const updateIncident = (id: string, change: IncidentChange) =>
  changed(post(`/incidents/${seg(id)}`, pick(change, ["status", "note", "finding", "impact", "aiSummary"])).then(incident));
/** 時間軸加一則註記 */
export const addIncidentNote = (id: string, text: string) => updateIncident(id, { note: text });

// ⌘K 指令面板裡只有範例資料的項目:服務、伺服器、自動化流程(原本在 assistant/CommandPalette.tsx)。
// 掛回去:CommandPalette 的清單併入這些項目(功能開關與頁面的過濾在 CommandPalette 做)。
import { useView } from "../sampleStubs";
import type { Entry } from "./CommandPalette";
import { arr, type Automation, type Server, type Service } from "../../models";

export function useSamplePaletteEntries(): Entry[] {
  const [services] = useView<Service[]>("services");
  const [servers] = useView<Server[]>("servers");
  const [autos] = useView<Automation[]>("automations");
  // 頁面 id "infrastructure"、"automation";服務、伺服器頁與流程分頁掛回去才有地方可跳
  return [
    ...arr<Service>(services).map((s): Entry => ({ id: `svc-${s.id}`, title: s.name, detail: "服務", icon: "shippingbox", section: "infrastructure", focus: s.id, feature: "infrastructure.services" })),
    ...arr<Server>(servers).map((s): Entry => ({ id: `srv-${s.id}`, title: s.name, detail: `伺服器 · ${s.region}`, icon: "server.rack", section: "infrastructure", focus: s.id, feature: "infrastructure.servers" })),
    ...arr<Automation>(autos).map((a): Entry => ({ id: `ai-${a.id}`, title: a.name, detail: "AI 自動化", icon: a.icon, section: "automation", focus: a.id, feature: "automation.flows" })),
  ];
}

// plugin visitors:監控 › 網站訪客(網站的會員與訪客統計,唯讀)。後端模組 visitors。
// 移除:刪掉 modules/visitors/ 整個資料夾,不用改其他檔案(監控頁的分頁自己少一個)。
import { lazy } from "react";
import type { WebPlugin } from "../registry.ts";
import { VISITORS_CRED_KIND, VISITORS_WRITES, visitorsTool, visitorsView } from "./server.ts";

const plugin: WebPlugin = {
  id: "visitors",
  moduleId: "visitors",
  views: { visitors: (call) => visitorsView(call) },
  actions: Object.fromEntries(["site_visitors", "visitors_settings"].map((name) => [name, (args, call) => visitorsTool(call, name, args)])),
  writes: VISITORS_WRITES,
  credentialKinds: [{ kind: VISITORS_CRED_KIND, label: "網站後台", method: "bearer", inputLabel: "管理員 API token(Bearer)" }],
  tabs: [{ section: "monitoring", key: "monitoring.visitors", label: "網站訪客", icon: "person.3", component: lazy(() => import("./VisitorsTab.tsx").then((m) => ({ default: m.VisitorsTab }))) }],
};

export default plugin;

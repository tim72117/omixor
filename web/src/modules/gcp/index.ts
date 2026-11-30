// plugin gcp:伺服器與服務 › GCP(Cloud Run、日誌、指標,唯讀)。後端模組 integrations。
// 移除:刪掉 modules/gcp/ 整個資料夾,不用改其他檔案。
import { lazy } from "react";
import type { WebPlugin } from "../registry.ts";
import { withConnect } from "../../server/integrations.ts";
import { GCP_WRITES, gcpTool, gcpView } from "./server.ts";

const ACTIONS = ["gcp_refresh", "gcp_revisions", "gcp_executions", "gcp_logs", "gcp_metrics", "gcp_settings"];

const plugin: WebPlugin = {
  id: "gcp",
  moduleId: "integrations",
  views: { gcp: (call) => withConnect(call, "gcp", gcpView(call)) },
  actions: Object.fromEntries(ACTIONS.map((name) => [name, (args, call) => gcpTool(call, name, args)])),
  writes: GCP_WRITES,
  tabs: [{ section: "infrastructure", key: "infrastructure.gcp", label: "GCP", component: lazy(() => import("./GcpTab.tsx").then((m) => ({ default: m.InfraGCPTab }))) }],
};

export default plugin;

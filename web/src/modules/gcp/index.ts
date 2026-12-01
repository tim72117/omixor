// plugin gcp:伺服器與服務 › GCP(Cloud Run、日誌、指標,唯讀)。後端模組 integrations。
// 移除:刪掉 modules/gcp/ 整個資料夾,不用改其他檔案。
import { lazy } from "react";
import type { WebPlugin } from "../registry.ts";

const plugin: WebPlugin = {
  id: "gcp",
  moduleId: "integrations",
  tabs: [{ section: "infrastructure", key: "infrastructure.gcp", label: "GCP", component: lazy(() => import("./GcpTab.tsx").then((m) => ({ default: m.InfraGCPTab }))) }],
};

export default plugin;

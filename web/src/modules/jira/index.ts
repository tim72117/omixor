// plugin jira:開發進度 › Jira(把 Jira 專案的 Issue 匯入組織的 Issue,只讀 Jira)。後端模組 jira。
// 移除:刪掉 modules/jira/ 整個資料夾,不用改其他檔案(開發進度的分頁自己少一個)。
import { lazy } from "react";
import type { WebPlugin } from "../registry.ts";
import { credentialMethod } from "./model.ts";
import { JIRA_CRED_KIND, JIRA_WRITES, jiraTool, jiraView } from "./server.ts";

const plugin: WebPlugin = {
  id: "jira",
  moduleId: "jira",
  views: { jira: (call) => jiraView(call) },
  actions: Object.fromEntries(["jira_setup", "jira_projects", "jira_import"].map((name) => [name, (args, call) => jiraTool(call, name, args)])),
  writes: JIRA_WRITES,
  credentialKinds: [{
    kind: JIRA_CRED_KIND, label: "Jira", method: "pat", methodOf: credentialMethod,
    inputLabel: "Jira API token(Cloud 寫「email:token」)或個人存取權杖",
  }],
  tabs: [{ section: "development", key: "development.jira", label: "Jira 匯入", icon: "square.and.arrow.down", component: lazy(() => import("./JiraTab.tsx").then((m) => ({ default: m.JiraTab }))) }],
};

export default plugin;

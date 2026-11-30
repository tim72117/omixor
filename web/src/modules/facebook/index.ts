// plugin facebook:AI 自動化 › 粉絲專頁(Facebook 粉絲專頁的貼文、成效、排程與草稿;只有組織管理員能發佈與排程)。後端模組 facebook。
// 移除:刪掉 modules/facebook/ 整個資料夾,不用改其他檔案(AI 自動化頁的分頁自己少一個)。
import { lazy } from "react";
import type { WebPlugin } from "../registry.ts";
import { FB_ACTIONS, FB_APP_CRED_KIND, FB_CRED_KIND, FB_WRITES, facebookTool, facebookView } from "./server.ts";

const plugin: WebPlugin = {
  id: "facebook",
  moduleId: "facebook",
  views: { facebook: (call) => facebookView(call) },
  actions: Object.fromEntries(FB_ACTIONS.map((name) => [name, (args, call) => facebookTool(call, name, args)])),
  writes: FB_WRITES,
  credentialKinds: [
    { kind: FB_CRED_KIND, label: "Facebook 粉絲專頁", method: "page_tokens", field: "serviceAccountJson", inputLabel: "各專頁的 Page access token(JSON)", placeholder: '貼上 {"pages":[{"id":"…","token":"…"}]}' },
    { kind: FB_APP_CRED_KIND, label: "Meta 應用程式", method: "app_secret", field: "serviceAccountJson", inputLabel: "App ID 與 App secret(JSON)", placeholder: '貼上 {"appId":"…","appSecret":"…"}' },
  ],
  tabs: [{ section: "automation", key: "automation.facebook", label: "粉絲專頁", icon: "hand.thumbsup", component: lazy(() => import("./FacebookTab.tsx").then((m) => ({ default: m.FacebookTab }))) }],
};

export default plugin;

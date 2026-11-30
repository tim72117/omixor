// plugin voice:CI/CD › 旁白發佈(旁白語音批次:送出工作、本機代理產生、試聽審核、發佈到網站)。後端模組 voice。
// 移除:刪掉 modules/voice/ 整個資料夾,不用改其他檔案(CI/CD 頁的分頁自己少一個)。
import { lazy } from "react";
import type { WebPlugin } from "../registry.ts";
import { VOICE_CRED_KIND, VOICE_WRITES, voiceJobsView, voiceTool, voiceView } from "./server.ts";

const plugin: WebPlugin = {
  id: "voice",
  moduleId: "voice",
  views: { voice: (call) => voiceView(call), voice_jobs: (call) => voiceJobsView(call) },
  actions: Object.fromEntries(["voice_job", "voice_jobs", "voice_settings", "voice_submit", "voice_cancel", "voice_retry", "voice_discard", "voice_publish"].map((name) => [name, (args, call) => voiceTool(call, name, args)])),
  writes: VOICE_WRITES,
  credentialKinds: [{ kind: VOICE_CRED_KIND, label: "旁白發佈", method: "bearer", inputLabel: "網站後台的管理員 API token(Bearer,只用來發佈)" }],
  tabs: [{ section: "pipelines", key: "pipelines.voice", label: "旁白發佈", icon: "waveform", component: lazy(() => import("./VoiceTab.tsx").then((m) => ({ default: m.VoiceTab }))) }],
};

export default plugin;

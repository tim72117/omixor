// 功能開關的判斷(純函式,見 features.ts 的說明):view「system」+ 後端能力 + plugin → 頁面與分頁開不開。
// 獨立成檔是為了不依賴 React 與 api,讓 web/contract 可以直接測(空頁面規則等)。
import { pluginMounted } from "./modules/registry.ts";
import { backendHas } from "./server/scope.ts";
import type { SectionId } from "./types";
import type { FeatureState, SystemView } from "./features.ts";

const ALWAYS_ON = new Set<string>(["settings", "system"]);
/** 核心沒有功能開關的頁面:後端有就顯示(動態:舊版歸在必要功能「總覽」底下) */
const NO_SWITCH = new Set<string>(["activity"]);

/**
 * web 才有、核心沒登記的分頁(永遠顯示)。頁面自己的開關開著時,即使核心登記的分頁全關,頁面也照樣顯示
 * 以後端 view「system」的 webOnlyTabs 為準(目前沒有後端送這個欄位);
 * 這份只給還沒讀到、或舊版後端沒有這個欄位時用。原本的開發進度 › GitLab 已併進 Repositories,現在沒有 web 獨有分頁
 */
export const WEB_ONLY_TABS_FALLBACK: Record<string, string[]> = {};

/** 這份 view 的 web 獨有分頁 */
export const webOnlyTabsOf = (view: SystemView | undefined): Record<string, string[]> => view?.webOnlyTabs ?? WEB_ONLY_TABS_FALLBACK;

export type Flags = {
  view?: SystemView;
  /** 功能開不開(系統層 && 組織層):系統層沒開放的關;清單裡有的照 enabled;清單沒列的當作沒有(關);
   *  清單還沒讀到(或讀不到)時用保守預設 */
  enabled: (key: string) => boolean;
  /** 頁面顯示不顯示(設定、系統永遠顯示) */
  visible: (section: SectionId | string) => boolean;
  feature: (key: string) => FeatureState | undefined;
  /** 後端有沒有編進這個選用模組(還沒讀到或舊版後端沒有 modules 時當作有) */
  hasModule: (id: string) => boolean;
  /** web 獨有分頁(section → 分頁) */
  webOnlyTabs: Record<string, string[]>;
  /** 還在讀(不要因此把人趕到預設落點) */
  loading: boolean;
};

/**
 * 核心有登記、但 web 版沒有畫面的功能(範例資料的畫面搬到 samples/ 了):功能清單(系統頁、設定 › 功能)不列。
 * 只在畫面隱藏:核心的清單與存著的值不變,macOS App 照舊用這些 key(core/model/features.go)。畫面做出來時從這裡拿掉
 */
const NO_WEB_SCREEN = new Set<string>([
  "overview",
  "development.overview", "development.pulls",
  "pipelines.runs", "pipelines.deployments", "pipelines.environments",
  "infrastructure.services", "infrastructure.servers", "infrastructure.map",
  "monitoring.alerts", "monitoring.dashboards", "monitoring.logs", "monitoring.rules",
  "incidents.oncall",
  "automation.inbox", "automation.flows", "automation.runs", "automation.insights",
  "assistant",
]);
/** 功能清單裡要不要列:沒有畫面的不列;分頁原本有、列得出來的一個都沒有的頁面也不列(例如沒編進旁白模組的 CI/CD) */
export function listedFeatures<T extends { key: string; parent?: string }>(items: T[]): T[] {
  const kept = items.filter((f) => !NO_WEB_SCREEN.has(f.key));
  const parents = new Set(items.map((f) => f.parent));
  const withTabs = new Set(kept.map((f) => f.parent));
  return kept.filter((f) => !parents.has(f.key) || withTabs.has(f.key));
}

/**
 * 還沒讀到(或讀不到)view「system」時的保守預設,同後端的 SystemFallback:
 * 實驗功能關(web 認得的實驗分頁列在這裡,對應 core/model/features.go 的 Experimental;也就是系統層預設不開放的);
 * 其他(已實作的)開。
 * 讀到清單後一律以清單為準。
 * 其中範例資料的分頁沒有畫面了(搬到 samples/),key 仍照核心列著(清單畫面用 listedFeatures 隱藏)。
 * 要和核心的實驗功能清單一致:core/model/features_web_test.go 比對這一份與 ALWAYS_ON(解析原始碼,改寫法要一起改測試)。
 */
const EXPERIMENTAL_FALLBACK = new Set<string>([
  "development.overview", "development.pulls",
  "pipelines.runs", "pipelines.deployments", "pipelines.environments",
  "infrastructure.services", "infrastructure.servers", "infrastructure.map",
  "monitoring.alerts", "monitoring.dashboards", "monitoring.logs", "monitoring.rules",
  "incidents.oncall",
  "automation.inbox", "automation.flows", "automation.runs", "automation.insights", "assistant",
  "familyAssistant", "mcpGateway",
]);
/** 保守預設下功能開不開:實驗功能關,分頁所屬的頁面也要開 */
export function fallbackEnabled(key: string): boolean {
  if (ALWAYS_ON.has(key)) return true;
  if (EXPERIMENTAL_FALLBACK.has(key)) return false;
  const dot = key.indexOf(".");
  return dot < 0 || fallbackEnabled(key.slice(0, dot));
}

/**
 * 選用模組擁有的功能 key:後端沒編進該模組(view system 的 modules 沒列)時這些功能一律當作關,畫面不顯示對應的分頁。
 * console(自建伺服器的舊後端)沒有 GitHub、GitLab 的 view 與 action,但功能清單仍有這個 key(核心登記的);
 * plugin 的分頁(例如 infrastructure.gcp)不用列在這裡:modules/registry.ts 的 pluginMounted 看它登記的 moduleId;
 * 不擋的話分頁會開著卻讀不到資料。
 * 自動執行(automation.runner,模組 id「runner」)是獨立軟體 omixor-runner(runner/),不是編進 server 的模組,所以這裡一律當作沒有:
 * 它沒有自己的分頁(執行紀錄在「執行日誌」,跟派發的開關走),不能讓它單獨撐住「AI 自動化」這個頁面。
 */
const MODULE_FEATURES: Record<string, string> = { "development.repos": "integrations", "automation.runner": "runner" };

export function flagsOf(view: SystemView | undefined): Flags {
  const map = new Map((view?.features ?? []).map((f) => [f.key, f]));
  const hasModule = (id: string) => !view?.modules || view.modules.includes(id);
  const enabled = (key: string) => {
    if (!backendHas(key)) return false; // 這個後端沒有的(omixor server),設定、系統也一樣
    if (MODULE_FEATURES[key] && !hasModule(MODULE_FEATURES[key])) return false;
    if (!pluginMounted(key, hasModule)) return false; // plugin 的分頁看它登記的後端模組
    if (ALWAYS_ON.has(key) || NO_SWITCH.has(key)) return true;
    if (!view) return fallbackEnabled(key);
    if (view.serverFeatures && view.serverFeatures[key] === false) return false;
    return map.get(key)?.enabled ?? false;
  };
  // 有 web 獨有分頁的頁面:頁面自己開著就顯示
  const webOnlyTabs = webOnlyTabsOf(view);
  // 空頁面規則(同核心 OrgSystemSettings.Enabled):頁面有登記分頁時,至少一個分頁實際開著才顯示;
  // 這裡的 enabled 還含後端模組、plugin 有沒有掛上,核心不知道,所以 web 再看一次(沒有登記分頁的頁面不受影響)
  const hasLiveTab = (s: string) => {
    const tabs = (view?.features ?? []).filter((f) => f.parent === s);
    return tabs.length === 0 || tabs.some((t) => enabled(t.key));
  };
  const visible = (s: string) => ((ALWAYS_ON.has(s) || NO_SWITCH.has(s)) && backendHas(s)) || (enabled(s) && hasLiveTab(s)) || ((webOnlyTabs[s]?.length ?? 0) > 0 && !!view && map.get(s)?.on === true);
  return {
    view,
    enabled,
    visible,
    feature: (k) => map.get(k),
    hasModule,
    webOnlyTabs,
    loading: !view || view.source === "loading",
  };
}


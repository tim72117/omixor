// 前端的 plugin 登錄:每個選用功能(plugin)放在 modules/<id>/ 一個資料夾,index.ts 預設匯出一個 WebPlugin。
// 資料夾刪掉 = 功能完全移除,不用改其他檔案;後端沒有對應的模組(hasModule)時,畫面自己把它藏起來、也不會去讀資料。
// 這個檔案不依賴 Vite 與 React 的執行期(contract 測試在 node 跑):清單由 setPlugins 給,
// 正式畫面在 registry.glob.ts 用 import.meta.glob 掃資料夾後呼叫(測試改塞假 plugin)。
import type { ComponentType, LazyExoticComponent } from "react";
import type { Call } from "../server/adapter.ts";
import type { Args } from "../server/args.ts";

/** plugin 在某頁面加的分頁。component 要用 React.lazy,沒掛上的 plugin 不會下載它的程式 */
export type PluginTab = {
  /** 頁面(sections 的 id,例如 infrastructure) */
  section: string;
  /** 功能 key「頁面.分頁」(核心 core/model/features.go 登記的,功能開關與後端能力清單都看這個) */
  key: string;
  label: string;
  /** 分頁選單的圖示(SIcon 名稱;沒給用預設) */
  icon?: string;
  component: ComponentType | LazyExoticComponent<ComponentType>;
};

/** plugin 擁有的組織憑證種類(核心 orgcreds 登記的 kind):通用的憑證卡片(OrgCredentialForm)與 org_credential_* 動作用它決定標籤、method 與輸入欄位 */
export type CredentialKindSpec = {
  /** 核心登記的 kind(例如 visitors) */
  kind: string;
  /** 畫面上的名稱 */
  label: string;
  /** 核心登記的 method(Methods 之一) */
  method: string;
  /** 種類有多個 method 時,依輸入的 token 決定這次用哪一個(例如 jira:帶「帳號:token」是 basic,否則 pat);沒給 = 一律 method */
  methodOf?: (token: string) => string;
  /** 輸入欄位:token = 一行 token(預設),serviceAccountJson = 貼 JSON */
  field?: "token" | "serviceAccountJson";
  /** 輸入欄位旁的說明(沒給 = 「個人存取權杖(PAT)」) */
  inputLabel?: string;
  /** JSON 欄位(field = serviceAccountJson)輸入框裡的提示(沒給 = 「貼上 JSON」) */
  placeholder?: string;
};

/** plugin 放在標題列的元件(lazy 的,沒掛上的 plugin 不會下載) */
export type PluginToolbarItem = ComponentType | LazyExoticComponent<ComponentType>;

export type WebPlugin = {
  /** plugin 的名稱(同資料夾名) */
  id: string;
  /** 後端的模組 id(GET /api/modules、view system 的 modules;features.ts 的 hasModule) */
  moduleId: string;
  /** 讀取:view 名稱 → 轉成核心 API(只給 omixor server 的 adapter 用) */
  views?: Record<string, (call: Call) => Promise<unknown>>;
  /** 動作或 tool 名稱 → 轉成核心 API */
  actions?: Record<string, (args: Args, call: Call) => Promise<unknown>>;
  /** 會改資料的 action 名稱(做完畫面要重讀;意思同 adapter.ts 的 WRITES,讀取的不能列) */
  writes?: string[];
  tabs?: PluginTab[];
  /** 標題列右側加的小元件(例如按鈕)。要用 React.lazy;元件自己決定要不要顯示(例如後端沒有功能時回 null) */
  toolbar?: PluginToolbarItem[];
  /** 這個 plugin 擁有的組織憑證種類(憑證本身的寫入是核心的路由,這裡只是畫面的標籤與送出格式) */
  credentialKinds?: CredentialKindSpec[];
};

let plugins: WebPlugin[] = [];

/** 換掉登錄的 plugin(id、view、action 名稱、分頁 key 不可重複,重複就丟錯,不默默覆蓋) */
export function setPlugins(list: WebPlugin[]) {
  const seen = new Map<string, Set<string>>();
  const claim = (kind: string, name: string, owner: string) => {
    const s = seen.get(kind) ?? seen.set(kind, new Set()).get(kind)!;
    if (s.has(name)) throw new Error(`plugin ${owner}:${kind}「${name}」已經有別的 plugin 登記了`);
    s.add(name);
  };
  for (const p of list) {
    claim("id", p.id, p.id);
    Object.keys(p.views ?? {}).forEach((n) => claim("view", n, p.id));
    Object.keys(p.actions ?? {}).forEach((n) => claim("action", n, p.id));
    (p.tabs ?? []).forEach((t) => claim("tab", t.key, p.id));
    (p.credentialKinds ?? []).forEach((c) => claim("credentialKind", c.kind, p.id));
  }
  plugins = [...list];
}

export const hasPlugin = (id: string) => plugins.some((p) => p.id === id);

const merged = <T,>(pick: (p: WebPlugin) => Record<string, T> | undefined): Record<string, T> => Object.assign({}, ...plugins.map((p) => pick(p) ?? {}));

export const pluginViews = () => merged((p) => p.views);
export const pluginActions = () => merged((p) => p.actions);
export const pluginWrites = (): string[] => plugins.flatMap((p) => p.writes ?? []);

/** plugin 登記的憑證種類(沒有 = undefined) */
export const pluginCredentialKind = (kind: string): CredentialKindSpec | undefined => plugins.flatMap((p) => p.credentialKinds ?? []).find((c) => c.kind === kind);

/** 標題列的 plugin 元件(依登記順序);給 hasModule 時只列後端有掛模組的(沒掛的元件不畫,也就不會去讀不存在的路由) */
export const pluginToolbar = (hasModule: (id: string) => boolean = () => true): PluginToolbarItem[] =>
  plugins.filter((p) => hasModule(p.moduleId)).flatMap((p) => p.toolbar ?? []);

/** 這個頁面加的分頁(不看後端有沒有模組:要不要顯示由 features.ts 的 enabled 判斷) */
export const pluginTabs = (section: string): PluginTab[] => plugins.flatMap((p) => p.tabs ?? []).filter((t) => t.section === section);

/** 這個功能 key 的後端模組有沒有掛上(features.ts 的 hasModule 傳進來);不是 plugin 的分頁一律 true */
export const pluginMounted = (key: string, hasModule: (id: string) => boolean): boolean => {
  const owner = plugins.find((p) => p.tabs?.some((t) => t.key === key));
  return !owner || hasModule(owner.moduleId);
};

/** 分頁 id(功能 key「頁面.分頁」的分頁部分) */
export const tabId = (t: PluginTab) => t.key.slice(t.key.indexOf(".") + 1);

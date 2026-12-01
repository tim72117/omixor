// 和核心 REST API 溝通的共用層:目前的組織、各領域檔(issues.ts、channels.ts …)用的 get / post / put,
// 以及寫入之後重讀畫面(changed)。不依賴 React 與瀏覽器(http、組織選擇由呼叫端給;api.ts 接上瀏覽器的,測試接假的)。
// 權限、組織隔離、受限專案一律由伺服器判斷,這裡不過濾。
// 要用新的核心路由時,server/webauth.go 的 webRoutes 也要開放(瀏覽器登入預設拒絕),
// 新的函式要登記在 contract/serverRoutes.test.ts(漏登記型別檢查不過)。
import { ApiError } from "../lib/http.ts";
import { seg } from "./args.ts";

export type ServerHttp = {
  /** GET,回傳整個 JSON 回應 */
  get: (url: string) => Promise<any>;
  /** POST,回傳回應的 result */
  post: (url: string, body: unknown) => Promise<any>;
  /** PUT,回傳回應的 result */
  put: (url: string, body: unknown) => Promise<any>;
};

export type ClientUser = { id: string; name: string; email?: string };

export type ClientDeps = {
  http: ServerHttp;
  /** 這個分頁選的組織(lib/orgSelection.ts);reload = 整頁重新載入 */
  org: { selected: () => string; select: (id: string) => void; reload: () => void };
  user: () => ClientUser | undefined;
  /** 有寫入成功(畫面要重讀) */
  onWrite: () => void;
};

export type Org = { id: string; name: string; symbol?: string; color?: string; note?: string; myRole?: string };

/** 登入者的帳號(email,沒有就 id) */
export const selfHandle = (user: Pick<ClientUser, "id" | "email"> | undefined): string => user?.email || user?.id || "";

export function createClient({ http, org, user, onWrite }: ClientDeps) {
  let known: Promise<Org[]> | undefined;

  const orgList = () => {
    if (known) return known;
    const asked: Promise<Org[]> = http.get("/api/orgs").then((b) => b?.result ?? []);
    known = asked;
    asked.catch(() => { if (known === asked) known = undefined; });
    return asked;
  };

  const current = async (): Promise<Org> => {
    const list = await orgList();
    const o = list.find((x) => x.id === org.selected()) ?? list[0];
    if (!o) throw new ApiError("還沒有加入任何組織", 403);
    if (!org.selected()) org.select(o.id);
    return o;
  };

  /** /api/orgs/<目前組織><path> */
  const orgPath = async (path: string) => `/api/orgs/${seg((await current()).id)}${path}`;

  return {
    /** 不限組織的核心路由(/api/orgs、/api/admin、/api/system) */
    http,
    /** 這個分頁的組織選擇 */
    selection: org,
    org: orgPath,
    orgList,
    get: async (path: string): Promise<any> => (await http.get(await orgPath(path)))?.result,
    post: async (path: string, body: unknown = {}): Promise<any> => http.post(await orgPath(path), body),
    put: async (path: string, body: unknown = {}): Promise<any> => http.put(await orgPath(path), body),
    /** 目前組織的 id、我在這個組織是不是管理員(只用來決定畫面能不能編輯;真正的權限由核心判斷) */
    orgId: async () => (await current()).id,
    isAdmin: async () => (await current()).myRole === "admin",
    self: () => selfHandle(user()),
    /** 下次重新讀組織清單(定期重讀、寫入之後) */
    forgetOrgs: () => { known = undefined; },
    written: onWrite,
  };
}

export type Client = ReturnType<typeof createClient>;
let active: Client | undefined;

/** 啟動時接一次(api.ts);之後各領域函式都用這一個 */
export function connect(deps: ClientDeps): Client {
  active = createClient(deps);
  return active;
}

export function client(): Client {
  if (!active) throw new Error("還沒有接上伺服器(server/client.ts 的 connect)");
  return active;
}

/** 目前組織的核心路由 */
export const get = <T = any>(path: string): Promise<T> => client().get(path);
/** 不限組織的核心路由:GET 回傳 result,POST、PUT 回傳回應的 result */
export const getRoot = async <T = any>(path: string): Promise<T> => (await client().http.get(path))?.result;
export const postRoot = <T = any>(path: string, body: unknown = {}): Promise<T> => client().http.post(path, body);
export const putRoot = <T = any>(path: string, body: unknown = {}): Promise<T> => client().http.put(path, body);
/** 不改資料的 POST(例如圖表渲染);會改資料的要包在 changed() 裡 */
export const post = <T = any>(path: string, body?: unknown): Promise<T> => client().post(path, body);
export const put = <T = any>(path: string, body?: unknown): Promise<T> => client().put(path, body);

/**
 * 每個寫入函式都用它包起來:成功後重讀畫面(查詢用的讀取函式不能包,否則會一直重讀);失敗照丟、不重讀。
 * 要伺服器向外部服務重新讀用下面的 refreshed。
 * 一個動作打好幾次時整個包一次。
 */
export async function changed<T>(work: Promise<T>): Promise<T> {
  const c = client();
  const out = await work;
  c.written();
  return out;
}

/**
 * 手動(或第一次打開)重新整理用:伺服器向外部服務讀到新資料(?refresh=1)後,讓畫面上的查詢重讀。
 * 查詢的 load 不能用它(查詢只能不帶 refresh 地讀,否則畫面會一直重讀)。
 */
export const refreshed = <T>(read: Promise<T>): Promise<T> => changed(read);

// 和 omixor server 溝通(畫面的 hooks)。
//   useQuery(查詢)      讀資料:查詢定義在各領域檔(server/*.ts、modules/<id>/api.ts),寫入也是那裡的函式
//   useRun()            執行寫入並追蹤忙碌與錯誤(按鈕用)
// 寫入函式(server/client.ts 的 changed)成功後重讀所有有人在看的資料。伺服器有變更時用 SSE 通知(lib/liveUpdates.ts),
// 收到就重讀;另外定期與分頁取得焦點時重讀(連不上 SSE 時靠這個)。
// 快取在 lib/viewStore.ts:同一個 key 不論幾個元件在看,只發一個請求、收到通知只重讀一次;沒人看的不重讀。
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { ViewStore, type ViewSnapshot, type ViewStatus } from "./lib/viewStore";
import { ApiError, getJSON as getHTTP, postJSON as postHTTP, putJSON as putHTTP } from "./lib/http";
import { currentAuth, refreshAuth } from "./auth/auth";
import { createLiveUpdates } from "./lib/liveUpdates";
import { connect } from "./server/client";
import { uploadAttachment } from "./server/attachments";
import { storeQuery, type Query, type StoreQuery } from "./server/query";
import { selectOrg, selectedOrg } from "./lib/orgSelection";

export { ApiError, unwrapPost } from "./lib/http";
export type { ViewSnapshot, ViewStatus } from "./lib/viewStore";

const org = { selected: selectedOrg, select: selectOrg, reload: () => window.location.reload() };
const client = connect({
  http: { get: async (url) => (await getHTTP<unknown>(url)).data, post: async (url, body) => (await postHTTP<unknown>(url, body)).data, put: async (url, body) => (await putHTTP<unknown>(url, body)).data },
  org,
  user: () => currentAuth()?.user,
  onWrite: () => refreshAll(),
});

/** 全部查詢共用的快取(除錯時可以看 viewStore.requests) */
export const viewStore = new ViewStore({ debounceMs: 80 });

/** 重讀所有有人在看的資料 */
function refreshAll() {
  client.forgetOrgs();
  viewStore.notify(["*"]);
}

const POLL_MS = 45_000;
/** SSE 通知正常時的定期重讀(沒有操作紀錄的變更、session 過期靠這個) */
const LIVE_POLL_MS = 150_000;
let polling = false;
/** 開始即時更新與定期重讀(只啟動一次;有人讀資料時呼叫) */
function startPolling() {
  if (polling) return;
  polling = true;
  let last = Date.now();
  const reread = () => {
    last = Date.now();
    void refreshAuth().catch(() => {}); // session 過期、別的分頁換人登入
    refreshAll();
  };
  const live = createLiveUpdates({
    // 只有看得到的分頁連(瀏覽器對同一主機的連線數有限)
    url: () => {
      const org = selectedOrg();
      return typeof EventSource !== "undefined" && currentAuth()?.user && org && document.visibilityState === "visible"
        ? `/api/orgs/${encodeURIComponent(org)}/events` : undefined;
    },
    open: (url) => new EventSource(url),
    onChange: () => { if (document.visibilityState === "visible") reread(); },
    now: () => Date.now(),
    later: (f, ms) => window.setTimeout(f, ms),
    cancel: (id) => window.clearTimeout(id as number),
  });
  const tick = (minGap: number) => {
    live.sync();
    if (document.visibilityState === "visible" && Date.now() - last >= minGap) reread();
  };
  window.setInterval(() => tick((live.healthy() ? LIVE_POLL_MS : POLL_MS) - 1000), 5000);
  window.addEventListener("focus", () => tick(5000));
  document.addEventListener("visibilitychange", () => tick(5000));
  live.sync();
}

/** 手動通知某些主題的資料變了(訂閱這些主題的查詢會重讀)。版本衝突後用來讓畫面重讀最新內容 */
export function refreshTopics(topics: string[]) {
  viewStore.notify(topics);
}

/** 上傳圖片到目前組織的附件(PNG、JPEG、GIF、WebP,上限 10 MB),回傳 /api/attachments/… 網址 */
export async function uploadImage(file: Blob): Promise<string> {
  if (file.size > 10 * 1024 * 1024) throw new ApiError("圖片太大,上限 10 MB");
  const data = await new Promise<string>((resolve, reject) => {
    const fr = new FileReader();
    fr.onload = () => resolve(String(fr.result).replace(/^data:[^,]*,/, ""));
    fr.onerror = () => reject(new ApiError("讀不到檔案"));
    fr.readAsDataURL(file);
  });
  return uploadAttachment(data);
}

/**
 * useQuery 的回傳值:可以拆成 `const [data, err, reload] = useQuery(…)`,
 * 也可以用欄位 `const v = useQuery(…); v.status`(搭配 components/ViewState)
 */
export type ViewResult<T> = [T | undefined, string | undefined, () => void] & {
  data: T | undefined;
  error: string | undefined;
  /** 有請求進行中(包括已經有資料、正在重讀) */
  loading: boolean;
  /** loading:還沒有資料也沒有錯誤;error:最後一次讀取失敗(data 可能還是上一次的);ready:有資料 */
  status: ViewStatus;
  reload: () => void;
};

function result<T>(snap: ViewSnapshot<T>, data: T | undefined, reload: () => void): ViewResult<T> {
  const status: ViewStatus = snap.error !== undefined ? "error" : data === undefined ? "loading" : "ready";
  return Object.assign([data, snap.error, reload] as [T | undefined, string | undefined, () => void], {
    data, error: snap.error, loading: snap.loading, status, reload,
  });
}

function useStoreKey<T>({ key, load, ownTopics }: StoreQuery, topics: string[], throttleMs: number) {
  startPolling();
  const topicsKey = topics.join(",");
  const ownKey = ownTopics.join(",");
  const subscribe = useCallback(
    (cb: () => void) =>
      // load 只由 key 決定(server/query.ts),所以取這個 key 那次 render 的即可;不能用 ref 指向最新的參數
      viewStore.subscribe(key, load, ownKey ? ownKey.split(",") : [], { topics: topicsKey ? topicsKey.split(",") : [], throttleMs }, cb),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key, ownKey, topicsKey, throttleMs],
  );
  const snap = useSyncExternalStore(subscribe, () => viewStore.get<T>(key));
  const reload = useCallback(() => viewStore.reload(key), [key]);
  return { snap, reload };
}

/** 換 key 時新的結果還沒回來:先顯示上一個 key 的結果(搜尋打字時清單不閃空白) */
function usePrevious<T>(key: string, snap: ViewSnapshot<T>): T | undefined {
  // 只記是哪個 key、內容向快取拿,不自己留一份:那份資料被丟掉(看不到了、過時了)這裡也跟著沒有
  const lastKey = useRef<string>();
  if (snap.data !== undefined) lastKey.current = key;
  const previous = lastKey.current === undefined ? undefined : viewStore.get<T>(lastKey.current).data;
  return snap.data ?? previous;
}

/**
 * 讀一個查詢(server/*.ts 的 …Query)。topics 是另外要監聽的主題(預設只聽查詢自己的與 "*");throttleMs 限制重讀頻率。
 * 資料第一次讀到前是 undefined;換參數、重新讀取期間保留上一次的結果。
 */
export function useQuery<T>(q: Query<T>, opts: { topics?: string[]; throttleMs?: number } = {}): ViewResult<T> {
  const stored = storeQuery(q);
  const { snap, reload } = useStoreKey<T>(stored, opts.topics ?? [], opts.throttleMs ?? 0);
  return result(snap, usePrevious(stored.key, snap), reload);
}

/** value 停止變動 ms 毫秒後才回傳新的值(搜尋輸入用) */
export function useDebounced<T>(value: T, ms = 250): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = window.setTimeout(() => setV(value), ms);
    return () => window.clearTimeout(t);
  }, [value, ms]);
  return v;
}

/** 執行非同步動作並追蹤忙碌與錯誤(按鈕用) */
export function useRun() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const run = async <T,>(f: () => Promise<T>): Promise<T | undefined> => {
    setBusy(true);
    setError(undefined);
    try {
      return await f();
    } catch (e: any) {
      setError(String(e?.message ?? e));
      return undefined;
    } finally {
      setBusy(false);
    }
  };
  return { busy, error, run, setError };
}

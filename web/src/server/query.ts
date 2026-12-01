// 畫面的查詢:api.ts 的 useQuery 讀它(快取與重讀在 lib/viewStore.ts)。規則:load 只能由 key 決定
// (viewStore 建立一筆時記下 load、之後重讀都用它,讀到「元件目前的參數」會把 A 的資料放到 B 底下),所以只用下面兩個函式建立。

export type Query<T> = {
  /** 快取的 key:同一個 key 不論幾個元件在看只讀一次 */
  key: string;
  /** 查詢自己的主題(refreshTopics 用);畫面另外要聽的在 useQuery 給 */
  topics: string[];
  load: () => Promise<T>;
};

/** 沒有參數的查詢;name 同時是它的主題 */
export function listQuery<T>(name: string, load: () => Promise<T>): Query<T> {
  return { key: name, topics: [name], load };
}

/** 有參數的查詢:參數在這裡就序列化定下來,之後呼叫端改了物件也不影響。name 要和其他查詢不同 */
export function paramQuery<A, T>(name: string, fetch: (args: A) => Promise<T>): (args: A) => Query<T> {
  return (args) => {
    const frozen = JSON.stringify(args);
    return { key: `${name}:${frozen}`, topics: [], load: () => fetch(JSON.parse(frozen) as A) };
  };
}

/** lib/viewStore.ts 的一筆:load 回 { data };key 與其他來源分開 */
export type StoreQuery = { key: string; load: () => Promise<{ data: unknown }>; ownTopics: string[] };
export const storeQuery = <T>(q: Query<T>): StoreQuery => ({ key: `query:${q.key}`, load: async () => ({ data: await q.load() }), ownTopics: q.topics });

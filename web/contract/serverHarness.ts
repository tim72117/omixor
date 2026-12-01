// server 資料層測試共用的假 http:make() 把它接給各領域函式(server/client.ts 的 connect,用最後一次 make 的那一個)。
// writes() 是寫入函式要求重讀的次數;reloads() 是要求整頁重新載入的次數。
import { connect, type ServerHttp } from "../src/server/client.ts";

export const ORGS = [{ id: "a", name: "A", myRole: "member" }, { id: "b", name: "B", myRole: "admin" }];

export function make(selected = "", reply: Record<string, unknown> = {}) {
  const calls: string[] = [];
  let org = selected;
  let reloads = 0;
  let writes = 0;
  const http: ServerHttp = {
    put: async (url, body) => {
      calls.push(`PUT ${url} ${JSON.stringify(body)}`);
      if (reply[url] instanceof Error) throw reply[url];
      return reply[url] ?? { id: "x" };
    },
    get: async (url) => {
      calls.push("GET " + url);
      if (url === "/api/orgs") return { result: reply[url] ?? ORGS };
      if (url === "/api/version") return { features: ["issue_accept"] };
      if (reply[url] instanceof Error) throw reply[url];
      return { result: reply[url] ?? [] };
    },
    post: async (url, body) => {
      calls.push(`POST ${url} ${JSON.stringify(body)}`);
      if (reply[url] instanceof Error) throw reply[url];
      return reply[url] ?? { id: "x" };
    },
  };
  const user = () => ({ id: "u1", name: "Amy", email: "amy@x" });
  const orgDeps = { selected: () => org, select: (v: string) => { org = v; }, reload: () => { reloads++; } };
  connect({ http, user, org: orgDeps, onWrite: () => { writes++; } });
  return { calls, writes: () => writes, org: () => org, reloads: () => reloads, posts: () => calls.filter((c) => c.startsWith("POST")) };
}

/** 失敗時的 HTTP 狀態(成功回 0) */
export const statusOf = (p: Promise<unknown>) => p.then(() => 0, (e: any) => e.status as number);

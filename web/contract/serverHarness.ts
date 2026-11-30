// server 資料層測試共用的假 http 與 adapter(serverAdapter.test.ts、serverCredentials.test.ts …)
import { createServerAdapter, type ServerHttp } from "../src/server/adapter.ts";

export const ORGS = [{ id: "a", name: "A", myRole: "member" }, { id: "b", name: "B", myRole: "admin" }];

export function make(selected = "", reply: Record<string, unknown> = {}) {
  const calls: string[] = [];
  let org = selected;
  let reloads = 0;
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
  const adapter = createServerAdapter({
    http, origin: "https://example.test", user: () => ({ id: "u1", name: "Amy", email: "amy@x" }),
    org: { selected: () => org, select: (v) => { org = v; }, reload: () => { reloads++; } },
  });
  return { adapter, calls, org: () => org, reloads: () => reloads };
}

/** 失敗時的 HTTP 狀態(成功回 0) */
export const statusOf = (p: Promise<unknown>) => p.then(() => 0, (e: any) => e.status as number);


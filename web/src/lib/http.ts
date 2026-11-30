// HTTP 細節(不依賴 React;api.ts 從這裡轉出,contract 測試直接 import 這個檔)
//

/** status:HTTP 狀態碼(action 才有);data:回應裡 error 以外的欄位(例如刪角色 409 的 code、taskCounts、total) */
export class ApiError extends Error {
  status: number;
  data?: Record<string, any>;
  constructor(message: string, status = 0, data?: Record<string, any>) {
    super(message);
    this.status = status;
    this.data = data;
  }
}

/** 讀回應內容:非 2xx 也要讀(內容有 error 與 current、currentVersion、taskCounts 等欄位);不是 JSON(例如代理的錯誤頁)回 null */
async function readBody(r: Response): Promise<any> {
  try {
    return await r.json();
  } catch {
    return null;
  }
}

function toApiError(r: { status: number }, body: any): ApiError {
  const { error, result: _result, ...rest } = body ?? {};
  return new ApiError(error ?? `HTTP ${r.status}`, r.status, Object.keys(rest).length ? rest : undefined);
}

/**
 * POST 回應 → 結果:失敗(有 error 或非 2xx)丟 ApiError;2xx 但內容不是 {result: …}(null、HTML 錯誤頁、代理吐的空回應)
 * 丟看得懂的 ApiError,而不是之後用到 undefined 才冒出 TypeError
 */
export function unwrapPost<T>(r: { ok: boolean; status: number }, body: any): T {
  if (body?.error || !r.ok) throw toApiError(r, body);
  if (body === null || typeof body !== "object" || Array.isArray(body) || !("result" in body)) {
    throw new ApiError(`伺服器回應的格式不對(HTTP ${r.status}),可能是連線被代理或閘道改寫了;請重新整理再試`, r.status);
  }
  return body.result as T;
}

export async function getJSON<T>(url: string): Promise<{ data: T }> {
  const r = await fetch(url);
  const body = await readBody(r);
  if (!r.ok) throw toApiError(r, body);
  return { data: body as T };
}

/** 寫入要帶的 CSRF 標頭(/api/orgs… 等核心 REST API 用 cookie 寫入時要帶;auth.ts 的登入 POST 也用這個) */
export const CSRF_HEADERS = { "X-Omixor-CSRF": "1" } as const;

/** 寫入共用:POST、PUT 都帶 CSRF 標頭並解開 {result} */
async function sendJSON<T>(method: "POST" | "PUT", url: string, args: unknown): Promise<{ data: T }> {
  const r = await fetch(url, {
    method,
    headers: { "Content-Type": "application/json", ...CSRF_HEADERS },
    body: JSON.stringify(args ?? {}),
  });
  const body = await readBody(r);
  return { data: unwrapPost<T>(r, body) };
}

export const postJSON = <T>(url: string, args: unknown) => sendJSON<T>("POST", url, args);

/** PUT(核心 REST 少數修改用,例如專案) */
export const putJSON = <T>(url: string, args: unknown) => sendJSON<T>("PUT", url, args);

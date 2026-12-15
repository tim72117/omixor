// 重查登入狀態後要採用哪一份(純函式,contract/auth.test.ts)。
import type { AuthStatus } from "./auth.ts";

/**
 * 原本已登入、這次只是暫時查不出(unavailable):沿用原本的登入狀態,只帶上原因,畫面不能因此卸載(草稿會全失)。
 * 其他情況照伺服器回的:真的登出沒有 unavailable;首次載入沒有上一份。
 */
export function nextAuthStatus(prev: AuthStatus | undefined, next: AuthStatus): AuthStatus {
  return prev?.loggedIn && !next.loggedIn && next.unavailable ? { ...prev, unavailable: next.unavailable } : next;
}

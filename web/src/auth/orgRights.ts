// 畫面上「能不能新增組織」(只決定按鈕顯示與否;真正的權限在後端)。不依賴 React(contract/serverOrgs.test.ts)。
import type { AuthStatus } from "./auth.ts";

/** 只有伺服器管理員(status 的 serverAdmin;核心建立時才真正判斷) */
export function canCreateOrg(auth: AuthStatus | undefined): boolean {
  return auth?.loggedIn === true && auth.user?.serverAdmin === true;
}

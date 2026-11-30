// 切換目前組織(側欄與 設定 › 組織 共用)。目前組織是每個分頁自己的選擇(lib/orgSelection.ts)
import { useEffect } from "react";
import type { OrgIndex } from "../models";
import { selectOrg, selectedOrg } from "./orgSelection";

/** 換自己的選擇,重新載入整頁(不留上一個組織的快取與畫面狀態) */
export function switchOrg(id: string) {
  selectOrg(id);
  window.location.reload();
}

/** 還沒選過時記下目前顯示的組織,之後清單順序變了也不會跟著跑 */
export function usePinSelectedOrg(idx: OrgIndex | undefined) {
  useEffect(() => {
    if (idx?.current && !selectedOrg()) selectOrg(idx.current);
  }, [idx?.current]);
}

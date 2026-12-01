// 值班表(view on_call,範例資料)
import { useView } from "../sampleStubs";
import { tOrNow } from "../../lib/format";
import { arr, type OnCallShift } from "../../models";

export const useOnCall = (): OnCallShift[] => arr<OnCallShift>(useView<OnCallShift[]>("on_call")[0]);

/** 目前的主要值班(原本「宣告事件」拿它當預設指揮官,SEV1、SEV2 並提示「會立即呼叫主要與次要值班」) */
export function currentPrimary(onCall: OnCallShift[], now = Date.now()): string | undefined {
  return onCall.find((s) => s.role === "Primary" && tOrNow(s.start) <= now && tOrNow(s.end) > now)?.person;
}

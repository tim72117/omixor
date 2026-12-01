// 結構編輯器能不能開始編輯(純函式,contract/cabinetView.test.ts)。
import type { CabinetView } from "../../models";

/**
 * 讀到的文件櫃才能編輯:要有結構、版本號,而且是要編輯的那個專案(切換專案時畫面上可能還是上一個的)。
 * 否則回 undefined,編輯器不能儲存(空白草稿存回去會蓋掉原本的區塊)。
 */
export function loadedCabinet(c: (Partial<CabinetView> & { project?: string }) | undefined, project: string): CabinetView | undefined {
  if (!c || !Array.isArray(c.layout) || typeof c.layoutVersion !== "number" || (c.project ?? "") !== project) return undefined;
  return { layout: c.layout, layoutVersion: c.layoutVersion, docs: Array.isArray(c.docs) ? c.docs : [] };
}

/** 「怎麼改結構」的提示:存結構要組織管理員(核心判斷),其他人看不到「編輯結構」按鈕 */
export const layoutHint = (canEdit: boolean) => (canEdit ? "左下「編輯結構」可調整" : "結構由組織管理員調整");

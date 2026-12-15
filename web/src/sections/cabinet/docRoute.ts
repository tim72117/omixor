// 文件櫃選中的文件存在網址:#/cabinet?doc=DOC-17&org=<組織 id>(重新整理、上一頁 / 下一頁、貼網址都開同一份)。
// 這裡是純函式(contract/docRoute.test.ts),接畫面的部分在 CabinetView。
// 帶組織是因為 DOC-<n> 只在一個組織內唯一:少了它,別的組織的連結會打開另一份同號的文件。
// 專案不用帶:文件編號在組織內不重複,向伺服器問得到它在哪個專案。

export const DOC_PARAM = "doc";
export const ORG_PARAM = "org";

/** 網址是使用者可以亂打的輸入:只認 DOC-<n>(大小寫不拘,回大寫),其他當作沒有 */
export function docIdOf(raw: string | undefined): string | undefined {
  const n = /^doc-(\d{1,12})$/i.exec(raw ?? "")?.[1];
  return n === undefined ? undefined : `DOC-${n}`;
}

/**
 * 網址指的是哪一份。org 和目前組織不同 → 不選,回 otherOrg 給畫面說明;
 * 網址有 org 但還不知道目前組織 → 先什麼都不選。沒有 org(舊連結)就當作目前組織。
 */
export function readDocRoute(doc: string | undefined, org: string | undefined, currentOrg: string | undefined): { id?: string; otherOrg?: string } {
  const id = docIdOf(doc);
  if (!id || !org || org === currentOrg) return { id };
  return currentOrg ? { otherOrg: org } : {};
}

/** 寫回網址的值(沒選文件就兩個都拿掉) */
export const docParams = (id: string | undefined, org: string | undefined) => ({ [DOC_PARAM]: id, [ORG_PARAM]: id ? org : undefined });

export type DocRouteState = {
  /** 網址指的文件 */
  id?: string;
  /** 畫面已經照著選好(或正在選)的文件 */
  revealed?: string;
  /** 編輯中的文件 */
  editing?: string;
  /** 開著新增文件或編輯結構的視窗:換專案會弄丟裡面的內容 */
  busy: boolean;
};

/**
 * 網址或編輯狀態變了之後要做什麼。
 *   restore = 編輯中而網址跑掉了(上一頁、貼網址):把網址改回編輯中的那份,打的內容不能因此消失
 *   reset   = 網址沒有文件  reveal = 切到網址指的文件(專案、區塊)  none = 不用動
 */
export function docRouteStep({ id, revealed, editing, busy }: DocRouteState): "restore" | "reset" | "reveal" | "none" {
  if (editing) return id === editing ? "none" : "restore";
  if (!id) return "reset";
  return busy || id === revealed ? "none" : "reveal";
}

// 文件編輯的存檔與版本衝突(畫面在 CabinetView 的 DocDetail、DocConflict)。
// 開始編輯時向伺服器讀一次文件,內文與版本是同一次回應;之後畫面因即時更新重讀,不影響這份基準。
// 存檔只送改過的欄位;改了內文就帶基準版本,伺服器發現別人改過回 409,不寫入。
import { ApiError } from "../../lib/http.ts";
import { getDoc, updateDoc, type DocChange, type DocContent } from "../../server/cabinet.ts";
import type { CabinetDoc } from "../../models/domain.ts";

export type EditBase = { title: string; body: string; version?: string };
export type EditText = { title: string; body: string };

const latestDoc = async (id: string): Promise<DocContent> => {
  const d = await getDoc(id);
  if (!d) throw new ApiError("找不到這份文件(可能已經被刪除,或你不再有權限)", 404);
  return d;
};

export async function loadEditBase(id: string): Promise<EditBase> {
  const d = await latestDoc(id);
  return { title: d.title, body: d.body, version: d.version };
}

/** 相對於基準改過的欄位(沒改回 undefined);version 是覆寫內文時要比對的版本 */
export function docChange(base: EditBase, text: EditText, version = base.version): DocChange | undefined {
  const change: DocChange = {
    ...(text.title !== base.title ? { title: text.title } : {}),
    ...(text.body !== base.body ? { body: text.body, ...(version ? { baseVersion: version } : {}) } : {}),
  };
  return Object.keys(change).length ? change : undefined;
}

/**
 * 存檔。成功(或沒改)回 undefined;版本衝突回目前最新的文件(沒有寫入),其他錯誤照丟。
 * overwrite = 使用者看過衝突後決定覆蓋的那個版本:只覆蓋那一版,之後又被改過一樣回衝突。
 */
export async function saveEdit(id: string, base: EditBase, text: EditText, overwrite?: string): Promise<DocContent | undefined> {
  const change = docChange(base, text, overwrite ?? base.version);
  if (!change) return undefined;
  try {
    await updateDoc(id, change);
    return undefined;
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 409 || !change.baseVersion) throw e;
    const latest = await latestDoc(id);
    if (latest.version === change.baseVersion) throw e; // 版本沒變:是別的原因
    return latest;
  }
}

/**
 * 右側要顯示哪一份文件。editing 是編輯中那份最後看到的樣子:清單裡沒有它了(被刪除、搬走、看不到了)
 * 還是顯示它(gone),編輯器不能卸載,打的內容才不會消失。
 */
export function detailDoc(docs: CabinetDoc[], selected: string | undefined, editing: CabinetDoc | undefined): { doc?: CabinetDoc; gone: boolean } {
  const doc = docs.find((d) => d.id === (editing?.id ?? selected));
  return doc || !editing ? { doc, gone: false } : { doc: editing, gone: true };
}

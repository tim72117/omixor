// 編輯中的草稿和伺服器版本的對照(純函式;畫面 DraftsPanel.tsx 用,測試在 contract/modulesFacebook.test.ts)。
// 草稿可能同時被別人或 AI(MCP fb_draft_save)改:畫面記著「打字前讀到的版本」(base),清單更新時比對,
// 沒衝突就跟上最新版本,衝突就保留使用者打的字、請他選。
import { isoToLocalInput, type Draft } from "./model.ts";

export type Edit = { id?: string; version?: number; pageId: string; message: string; link: string; image: string; imageUrl: string; proposed: string; source: string };
/** edit 是畫面上的內容;base 是它從哪個版本改起 */
export type EditState = { edit: Edit; base: Edit };

export const blank = (pageId: string): Edit => ({ pageId, message: "", link: "", image: "", imageUrl: "", proposed: "", source: "" });
export const fromDraft = (d: Draft): Edit => ({
  id: d.id, version: d.version, pageId: d.pageId, message: d.message, link: d.link, image: d.imageAttachment, imageUrl: d.imageUrl,
  proposed: isoToLocalInput(d.scheduledAt), source: d.source,
});
export const loaded = (e: Edit): EditState => ({ edit: e, base: e });

const CONTENT = ["pageId", "message", "link", "image", "proposed", "source"] as const;
export const sameContent = (a: Edit, b: Edit) => CONTENT.every((k) => a[k] === b[k]);

export type DraftSync =
  | { kind: "keep" }
  /** 沒有衝突:換成 state */
  | { kind: "adopt"; state: EditState }
  /** 兩邊都改了:server 是對方的版本 */
  | { kind: "conflict"; server: Draft }
  | { kind: "deleted" };

/**
 * server 是清單裡同一份草稿(清單裡沒有是 undefined);complete = 清單是全部草稿(不完整時沒看到不代表被刪)
 */
export function syncDraft({ edit, base }: EditState, server: Draft | undefined, complete: boolean): DraftSync {
  if (!base.id) return { kind: "keep" };
  if (!server) return complete ? { kind: "deleted" } : { kind: "keep" };
  if (server.version <= (base.version ?? 0)) return { kind: "keep" }; // 清單比手上的舊(剛存完還沒重讀)
  const fresh = fromDraft(server);
  if (sameContent(edit, base) || sameContent(edit, fresh)) return { kind: "adopt", state: loaded(fresh) };
  // 內容沒被改,只是狀態變了(例如發佈失敗):保留打的字,換到新版本
  if (sameContent(fresh, base)) return { kind: "adopt", state: { edit: { ...edit, version: fresh.version }, base: fresh } };
  return { kind: "conflict", server };
}

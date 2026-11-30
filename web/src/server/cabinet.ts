// 文件櫃(cabinet_query、cabinet_doc_*、doc_save)→ 核心 REST /api/orgs/{org}/cabinet、/docs。給 adapter.ts 用。
// 編輯結構(cabinet_layout_save)要組織管理員(核心判斷)。不提供匯入(cabinet/import)與專案管理(在 projects.ts)。
import { ApiError } from "../lib/http.ts";
import type { Call } from "./adapter.ts";
import { pick, query, seg, type Args } from "./args.ts";
import { projectList } from "./projects.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES) */
export const CABINET_WRITES = ["doc_save", "cabinet_doc_delete", "cabinet_layout_save"];

const doc = (d: any) => d && { ...d, tags: d.tags ?? [] };

/** 找不到(404)當成沒有:畫面用 null 表示 */
const orNull = <T>(p: Promise<T>) => p.catch((e) => { if (e instanceof ApiError && e.status === 404) return null; throw e; });

/** 某個專案(空 = 未分專案)的結構與文件。讀不到就丟錯,不能當成空結構(空結構存回去會蓋掉原本的區塊) */
async function cabinetContent(call: Call, project: string) {
  const cab = await call.get("/cabinet" + query({ project }, ["project"]));
  if (cab?.layout === undefined) throw new ApiError("讀不到文件櫃結構", 502);
  return { project: cab.project ?? project, layout: cab.layout ?? [], docs: (cab.docs ?? []).map(doc), layoutSaved: !!cab.layoutSaved, layoutVersion: cab.layoutVersion ?? 0 };
}

/** view cabinet:未分專案的文件櫃(組織設定的結構編輯、角色的文件存取範圍用) */
export const cabinetView = (call: Call) => cabinetContent(call, "");

/** 某個專案的文件櫃,加上組織的專案清單(給專案切換用) */
async function cabinetQuery(call: Call, args: Args) {
  const cab = await cabinetContent(call, typeof args.project === "string" ? args.project : "");
  let projects: any[] = [];
  let projectsError: string | undefined;
  try {
    projects = await projectList(call);
  } catch (e: any) {
    projectsError = String(e?.message ?? e);
  }
  return { ...cab, projects, ...(projectsError ? { projectsError } : {}) };
}

/** 不認得的名稱回 undefined */
export async function cabinetTool(call: Call, name: string, args: Args): Promise<unknown> {
  const one = (rest = "") => `/docs/${seg(args.id)}${rest}`;
  switch (name) {
    case "cabinet_query": return cabinetQuery(call, args);
    // expectedVersion 是樂觀鎖:別人先存過核心回 409(ApiError.data.currentVersion,畫面據此提示重新載入)
    case "cabinet_layout_save": return call.post("/cabinet/layout", pick(args, ["project", "layout", "expectedVersion"]));
    case "cabinet_doc_get": return doc(await orNull(call.get(one())));
    // 文件套用的範本(沒有 = null,畫面照 Markdown 顯示);整頁 HTML 由畫面產生(lib/docPage.ts)
    case "cabinet_doc_template": return (await orNull(call.get(one("/template")))) ?? { template: null };
    case "cabinet_doc_delete": await orNull(call.post(one("/delete"))); return null; // 已經不在了不算錯
    case "doc_save":
      // 有 id = 修改(給 project 就是搬到那個專案,空字串 = 未分專案);沒有 = 建立
      return args.id
        ? doc(await call.post(one(), pick(args, ["title", "body", "section", "tab", "tags", "project"])))
        : doc(await call.post("/docs", pick(args, ["project", "title", "body", "section", "tab", "tags"])));
  }
  return undefined;
}

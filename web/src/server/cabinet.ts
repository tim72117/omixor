// 文件櫃 → 核心 REST /api/orgs/{org}/cabinet、/docs。編輯結構要組織管理員(核心判斷)。不提供匯入(cabinet/import);專案管理在 projects.ts。
import { ApiError } from "../lib/http.ts";
import type { CabinetDoc, CabinetQuery, CabinetSection, CabinetView, Project } from "../models/domain.ts";
import type { DocPageTemplate } from "../lib/docPage.ts";
import { changed, get, post } from "./client.ts";
import { pick, query, seg } from "./args.ts";
import { listQuery, paramQuery } from "./query.ts";
import { listProjects } from "./projects.ts";

export type CabinetContent = CabinetView & { project: string; layoutSaved: boolean };

const doc = (d: any): CabinetDoc => d && { ...d, tags: d.tags ?? [] };

/** 找不到(404)當成沒有:畫面用 null 表示 */
const orNull = <T>(p: Promise<T>) => p.catch((e) => { if (e instanceof ApiError && e.status === 404) return null; throw e; });

/** 某個專案(空 = 未分專案)的結構與文件。讀不到就丟錯,不能當成空結構(空結構存回去會蓋掉原本的區塊) */
export async function cabinetContent(project = ""): Promise<CabinetContent> {
  const cab = await get("/cabinet" + query({ project }, ["project"]));
  if (cab?.layout === undefined) throw new ApiError("讀不到文件櫃結構", 502);
  return { project: cab.project ?? project, layout: cab.layout ?? [], docs: (cab.docs ?? []).map(doc), layoutSaved: !!cab.layoutSaved, layoutVersion: cab.layoutVersion ?? 0 };
}
/** 未分專案的文件櫃(組織設定的結構編輯、角色的文件存取範圍用) */
export const cabinetQuery = listQuery("cabinet", () => cabinetContent(""));

/** 某個專案的文件櫃,加上組織的專案清單(給專案切換用);專案清單讀不到只放 projectsError */
export async function cabinetWithProjects(project: string): Promise<CabinetQuery> {
  const cab = await cabinetContent(project);
  let projects: Project[] = [];
  let projectsError: string | undefined;
  try {
    projects = await listProjects();
  } catch (e: any) {
    projectsError = String(e?.message ?? e);
  }
  return { ...cab, projects, ...(projectsError ? { projectsError } : {}) };
}
export const projectCabinetQuery = paramQuery("projectCabinet", cabinetWithProjects);

const one = (id: string, rest = "") => `/docs/${seg(id)}${rest}`;

/** 單一文件的讀取多帶內文版本(整份覆寫時當 baseVersion) */
export type DocContent = CabinetDoc & { version?: string };
export const getDoc = async (id: string): Promise<DocContent | null> => doc(await orNull(get(one(id))));

/** 文件套用的範本(沒有 = null,畫面照 Markdown 顯示);整頁 HTML 由畫面產生(lib/docPage.ts) */
export const docTemplate = async (id: string): Promise<{ template: DocPageTemplate | null }> =>
  (await orNull(get(one(id, "/template")))) ?? { template: null };

export type NewDoc = { project?: string; title: string; body: string; section: string; tab?: string; tags?: string[] };
export const createDoc = (input: NewDoc) => changed(post("/docs", pick(input, ["project", "title", "body", "section", "tab", "tags"])).then(doc));

/** 給 project 就是搬到那個專案(空字串 = 未分專案);baseVersion 只在給 body 時有用:別人改過核心回 409,不寫入 */
export type DocChange = { title?: string; body?: string; section?: string; tab?: string; tags?: string[]; project?: string; baseVersion?: string };
export const updateDoc = (id: string, change: DocChange) => changed(post(one(id), pick(change, ["title", "body", "section", "tab", "tags", "project", "baseVersion"])).then(doc));

/** 已經不在了不算錯 */
export const deleteDoc = (id: string) => changed(orNull(post(one(id, "/delete"))).then(() => null));

/** expectedVersion 是樂觀鎖:別人先存過核心回 409(ApiError.data.currentVersion,畫面據此提示重新載入) */
export type CabinetLayoutInput = { project?: string; layout: CabinetSection[]; expectedVersion: number };
export const saveCabinetLayout = (input: CabinetLayoutInput) => changed(post("/cabinet/layout", pick(input, ["project", "layout", "expectedVersion"])));

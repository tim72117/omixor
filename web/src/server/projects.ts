// 專案(view projects、project_create / update / delete、專案成員 project_member*、倉庫連結 project_repo_*)→ 核心 REST /api/orgs/{org}/projects。給 adapter.ts 用。
// 權限由核心判斷:新增、修改、刪除、倉庫連結要組織管理員;成員的增刪改要組織管理員或專案管理員。
import type { Call } from "./adapter.ts";
import { pick, seg, type Args } from "./args.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES) */
export const PROJECT_WRITES = ["project_create", "project_update", "project_delete", "project_member_set", "project_member_remove", "project_repo_link", "project_repo_unlink"];

const project = (p: any) => p && { ...p, repos: p.repos ?? [] };

/** 組織的專案清單(view projects 與 cabinet_query 共用) */
export async function projectList(call: Call): Promise<any[]> {
  return ((await call.get("/projects")) ?? []).map(project);
}

const FIELDS = ["name", "description", "key", "restricted"];

/** 不認得的名稱回 undefined */
export async function projectTool(call: Call, name: string, args: Args): Promise<unknown> {
  switch (name) {
    case "project_create": return project(await call.post("/projects", pick(args, FIELDS)));
    case "project_update": return project(await call.put(`/projects/${seg(args.id)}`, pick(args, FIELDS)));
    case "project_delete": return call.post(`/projects/${seg(args.id)}/delete`);
    case "project_members": return (await call.get(`/projects/${seg(args.id)}/members`)) ?? [];
    case "project_member_set": return call.post(`/projects/${seg(args.id)}/members`, pick(args, ["actor", "role"]));
    case "project_member_remove": return call.post(`/projects/${seg(args.id)}/members/remove`, pick(args, ["actor"]));
    case "project_repo_link": return project(await call.post(`/projects/${seg(args.id)}/repos`, pick(args, ["repo"])));
    case "project_repo_unlink": return project(await call.post(`/projects/${seg(args.id)}/repos/delete`, pick(args, ["repo"])));
  }
  return undefined;
}

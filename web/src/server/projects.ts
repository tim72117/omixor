// 專案、專案成員、倉庫連結 → 核心 REST /api/orgs/{org}/projects。
// 權限由核心判斷:新增、修改、刪除、倉庫連結要組織管理員;成員的增刪改要組織管理員或專案管理員。
import type { Project, ProjectMember } from "../models/domain.ts";
import { changed, get, post, put } from "./client.ts";
import { pick, seg } from "./args.ts";
import { listQuery, paramQuery } from "./query.ts";

const project = (p: any): Project => p && { ...p, repos: p.repos ?? [] };
const one = (id: string, rest = "") => `/projects/${seg(id)}${rest}`;

export const listProjects = async (): Promise<Project[]> => ((await get("/projects")) ?? []).map(project);
export const projectsQuery = listQuery("projects", listProjects);

const FIELDS = ["name", "description", "key", "restricted"];
export type ProjectInput = { name?: string; description?: string; key?: string; restricted?: boolean };

export const createProject = (input: ProjectInput) => changed(post("/projects", pick(input, FIELDS)).then(project));
export const updateProject = (id: string, input: ProjectInput) => changed(put(one(id), pick(input, FIELDS)).then(project));
export const deleteProject = (id: string) => changed(post(one(id, "/delete")));

export const listProjectMembers = async (id: string): Promise<ProjectMember[]> => (await get(one(id, "/members"))) ?? [];
export const projectMembersQuery = paramQuery("projectMembers", listProjectMembers);

export const setProjectMember = (id: string, actor: string, role: string) => changed(post(one(id, "/members"), { actor, role }));
export const removeProjectMember = (id: string, actor: string) => changed(post(one(id, "/members/remove"), { actor }));
export const linkProjectRepo = (id: string, repo: string) => changed(post(one(id, "/repos"), { repo }).then(project));
export const unlinkProjectRepo = (id: string, repo: string) => changed(post(one(id, "/repos/delete"), { repo }).then(project));

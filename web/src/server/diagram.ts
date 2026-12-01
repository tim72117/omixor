// 圖表渲染 → 核心 REST POST /api/orgs/{org}/diagram/render。純渲染、不存資料,所以不是寫入。
import { post } from "./client.ts";

export type RenderedDiagram = { svg?: string; width?: number; height?: number; warnings?: string[]; error?: string };

export const renderDiagram = (kind: string, spec: string) => post<RenderedDiagram>("/diagram/render", { kind, spec });

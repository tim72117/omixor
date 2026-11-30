// AI 自動化畫面內共用的資料(Swift 的 AutoShared;範例分頁用的小元件在 samples/automation/sampleShared.tsx)
import { createContext, useContext } from "react";
import type { AgentsView } from "../../models";

export type AutoData = { agents?: AgentsView; agentsError?: string; loaded: boolean };
export const AutoCtx = createContext<AutoData>({ loaded: false });
export const useAuto = () => useContext(AutoCtx);

// 範例畫面(不會打包進產品)還在用、正式程式已經沒有的東西:只為了通過型別檢查,沒有後端。
import { useOmixor as useShared } from "../lib/directory";
import type { Automation, Repository, Service } from "../models";
import type { Nav } from "../types";

const noBackend = async <T>(name: string): Promise<T> => {
  throw new Error(`範例畫面沒有後端(${name})`);
};
export const tool = <T = unknown>(name: string, _args: Record<string, unknown> = {}) => noBackend<T>(name);
export const action = <T = unknown>(name: string, _args: Record<string, unknown> = {}) => noBackend<T>(name);

/** [資料, 錯誤, 重新讀取]:永遠還沒有資料 */
export const useView = <T = any>(_name: string, _topics: string[] = []): [T | undefined, string | undefined, () => void] => [undefined, undefined, () => {}];
/** [清單, 錯誤, 已經有結果] */
export const useList = <T>(_name: string): [T[], string | undefined, boolean] => [[], undefined, false];
export const useVersion = (_throttleMs = 0): number => 0;

/** 正式的共用資料加上沒有後端的服務、倉庫、自動化、環境與時間範圍 */
export function useOmixor() {
  return {
    ...useShared(),
    services: [] as Service[],
    repos: [] as Repository[],
    automations: [] as Automation[],
    nav: undefined as Nav | undefined,
    service: (_id: string): Service | undefined => undefined,
  };
}

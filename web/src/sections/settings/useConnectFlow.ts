// 「整頁導去平台授權、回來按完成」這個流程在畫面上的共用部分(GitHub / GitLab / Google 登入與 Meta 登入)。
import { action, useRun } from "../../api";
import { useRouteParam } from "../../lib/nav";

type Options = {
  /** 回呼導回畫面時網址帶的參數名 */
  param: string;
  start: string;
  finish: string;
  args?: Record<string, unknown>;
  /** 整頁導過去之前確認網址;不對就丟錯 */
  checkURL: (url: string) => string;
};

export function useConnectFlow({ param, start, finish, args = {}, checkURL }: Options) {
  const [result, setResult] = useRouteParam(param);
  const { busy, error, run } = useRun();
  return {
    result, busy, error,
    start: () => run(async () => {
      setResult(undefined);
      const r = await action<{ url: string }>(start, args);
      window.location.assign(checkURL(r.url));
    }),
    finish: () => run(async () => {
      await action(finish, args);
      setResult(undefined);
    }),
  };
}

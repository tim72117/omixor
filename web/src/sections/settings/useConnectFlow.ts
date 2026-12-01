// 「整頁導去平台授權、回來按完成」這個流程在畫面上的共用部分(GitHub / GitLab / Google 登入與 Meta 登入)。
import { useRun } from "../../api";
import { useRouteParam } from "../../lib/nav";

type Options = {
  /** 回呼導回畫面時網址帶的參數名 */
  param: string;
  /** 拿授權頁網址 */
  start: () => Promise<{ url: string }>;
  /** 授權回來後完成連線 */
  finish: () => Promise<unknown>;
  /** 整頁導過去之前確認網址;不對就丟錯 */
  checkURL: (url: string) => string;
};

export function useConnectFlow({ param, start, finish, checkURL }: Options) {
  const [result, setResult] = useRouteParam(param);
  const { busy, error, run } = useRun();
  return {
    result, busy, error,
    start: () => run(async () => {
      setResult(undefined);
      const r = await start();
      window.location.assign(checkURL(r.url));
    }),
    finish: () => run(async () => {
      await finish();
      setResult(undefined);
    }),
  };
}

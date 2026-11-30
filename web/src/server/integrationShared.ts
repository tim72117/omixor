// GitHub、GitLab、GCP 的資料轉換共用的小工具(github.ts、gitlab.ts、gcp.ts、codeRepos.ts)。不依賴 React 與瀏覽器。

/** 一次讀取的結果:成功有 data,失敗有 error(核心的固定句子,不帶 token 與上游內容) */
export type Attempt<T> = { data?: T; error?: string };

export const errorText = (e: unknown) => String((e as any)?.message ?? e);

/** 讀取失敗不丟出去:view 要能在上游出錯、限流、沒有憑證時照樣顯示(錯誤放進 snapshot.error) */
export async function attempt<T>(read: () => Promise<T>): Promise<Attempt<T>> {
  try {
    return { data: await read() };
  } catch (e) {
    return { error: errorText(e) };
  }
}

/** 重新整理 = 核心的 ?refresh=1(讀取的 action,不列在 adapter 的 WRITES,否則畫面會一直重讀) */
export const refreshQuery = (refresh: boolean) => (refresh ? "?refresh=1" : "");

/** 限流時內容是舊資料:畫面用既有的錯誤橫幅提醒(沒有就不顯示;更新時間畫面本來就有) */
export const staleNotice = (platform: string, rateLimited: boolean | undefined): string | undefined =>
  rateLimited ? `${platform} 限流或額度快用完,顯示的是快取的舊資料,稍後再重新整理` : undefined;

/** snapshot.error:讀取的錯誤優先,其次限流的提醒 */
export const snapshotError = (platform: string, a: Attempt<{ rateLimited?: boolean }>) => a.error ?? staleNotice(platform, a.data?.rateLimited);

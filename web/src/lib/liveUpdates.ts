// 即時更新:接伺服器的 SSE(GET /api/orgs/{org}/events),收到「有變更」就讓呼叫端重讀。事件不帶內容。
// 不依賴 React 與瀏覽器(EventSource、時鐘由呼叫端給;測試在 contract/liveUpdates.test.ts)。
//
//   - sync() 要定期呼叫(api.ts 的輪詢):該連的網址變了(換組織、分頁藏起來、回到前景)就關掉重開
//   - 伺服器定時關連線,瀏覽器自己重連;連續失敗或伺服器拒絕時 healthy() 是 false,呼叫端照舊定期重讀
//   - 伺服器拒絕(非 200,例如 429、403)或送 end 之後,隔 retryMs 才再連

export type EventSourceLike = {
  addEventListener: (type: string, f: () => void) => void;
  close: () => void;
  /** 0 連線中、1 已連上、2 已關閉(不會自己重連) */
  readyState: number;
};

export type LiveDeps = {
  /** 現在該連哪裡;undefined = 不要連 */
  url: () => string | undefined;
  open: (url: string) => EventSourceLike;
  onChange: () => void;
  now: () => number;
  later: (f: () => void, ms: number) => unknown;
  cancel: (id: unknown) => void;
  /** 兩次 onChange 至少隔多久(角色連續寫入時不要一直重讀) */
  minGapMs?: number;
  retryMs?: number;
};

const CLOSED = 2;

export function createLiveUpdates({ url, open, onChange, now, later, cancel, minGapMs = 3000, retryMs = 60_000 }: LiveDeps) {
  let source: EventSourceLike | undefined;
  let connected: string | undefined;
  let ready = false;
  let errors = 0;
  let retryAt = 0;
  let lastChange = -Infinity;
  let timer: unknown;

  const close = () => {
    source?.close();
    source = connected = undefined;
    ready = false;
    errors = 0;
    if (timer !== undefined) cancel(timer);
    timer = undefined;
  };

  const changed = () => {
    if (timer !== undefined) return;
    const fire = () => { timer = undefined; lastChange = now(); onChange(); };
    const wait = lastChange + minGapMs - now();
    if (wait <= 0) fire();
    else timer = later(fire, wait);
  };

  /** 放棄這條連線,過一陣子再試 */
  const giveUp = () => {
    close();
    retryAt = now() + retryMs;
  };

  const connect = (to: string) => {
    const s = open(to);
    source = s;
    connected = to;
    const on = (type: string, f: () => void) => s.addEventListener(type, () => { if (source === s) f(); });
    const alive = () => { ready = true; errors = 0; };
    on("ready", alive);
    on("change", () => { alive(); changed(); });
    // 伺服器不讓看了(登出、移出組織):重讀一次讓畫面反映出來
    on("end", () => { giveUp(); onChange(); });
    on("error", () => {
      if (s.readyState === CLOSED) giveUp();
      else errors++;
    });
  };

  return {
    sync() {
      const want = url();
      if (source && connected !== want) close();
      if (!source && want !== undefined && now() >= retryAt) connect(want);
    },
    /** 現在靠得住嗎(靠不住時呼叫端用原本的輪詢間隔) */
    healthy: () => ready && errors < 2,
    stop: close,
  };
}

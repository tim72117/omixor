// 旁白發佈(plugin voice)畫面用的資料格式與純函式(不依賴 React 與瀏覽器;contract 測試在 node 跑)。
// 資料來自核心 REST /api/orgs/{org}/integrations/voice(core/modules/voice/routes.go)。

export type JobState = "queued" | "running" | "review" | "published" | "cancelled" | "failed";
export type JobKind = "batch" | "collect";

export const STATE: Record<JobState, { label: string; icon: string; color: string }> = {
  queued: { label: "排隊中", icon: "clock", color: "gray" },
  running: { label: "執行中", icon: "arrow.triangle.2.circlepath", color: "blue" },
  review: { label: "待審核", icon: "hand.raised.fill", color: "purple" },
  published: { label: "已發佈", icon: "checkmark.seal.fill", color: "green" },
  cancelled: { label: "已取消", icon: "slash.circle", color: "gray" },
  failed: { label: "失敗", icon: "xmark.circle.fill", color: "red" },
};

/** 還會變的狀態(畫面要定時重讀) */
export const isActive = (s: string) => s === "queued" || s === "running";
/** 可以取消 */
export const canCancel = (s: string) => s === "queued" || s === "running" || s === "review";
/** 可以重試(放回排隊):失敗的工作;匯入的舊紀錄不能重跑(伺服器也會擋) */
export const canRetry = (j: Pick<Job, "state" | "options">) => j.state === "failed" && !j.options?.importedFrom;
/** 可以從清單移除:已經結束的 */
export const canDiscard = (s: string) => s === "published" || s === "cancelled" || s === "failed";
/** 可以發佈 */
export const canPublish = (s: string) => s === "review";

export type FileSummary = { path: string; sha256: string; size: number; publish?: string };
export type Actor = { name?: string; handle?: string } | null | undefined;
export type Job = {
  id: string; kind: JobKind; state: JobState; script: string; options?: Record<string, unknown>;
  requestedBy?: string; agent?: string; leaseUntil?: string | null; message?: string;
  createdAt: string; updatedAt: string; publishedAt?: string | null; publishedBy?: string;
  files: FileSummary[]; audioCount: number;
};
export type Audio = { segment: string; url: string; seconds: number };
export type DetailFile = FileSummary & { course?: string; lesson?: string; isNew: boolean; diff: string; diffTruncated?: boolean };
export type JobDetail = Omit<Job, "files"> & { files: DetailFile[]; audio: Audio[]; log?: string };

/** 試聽只播 Google Cloud Storage 的物件網址(伺服器收件時已檢查;畫面的 CSP 也只開放這個主機,這裡再擋一次) */
export function playableAudio(url: string): boolean {
  try {
    const u = new URL(url);
    return u.protocol === "https:" && u.hostname === "storage.googleapis.com" && !u.username && !u.port;
  } catch {
    return false;
  }
}

/** 旁白清單路徑的顯示:去掉旁白專案的資料夾前綴 */
export const shortPath = (p: string) => p.replace(/^web\/src\/content\/live\//, "");

export function jobTitle(j: Pick<Job, "kind" | "script">): string {
  const kind = j.kind === "collect" ? "收結果" : "送出批次";
  const target = j.script ? shortPath(j.script) : j.kind === "batch" ? "全部腳本" : "";
  return target ? `${kind} · ${target}` : kind;
}

/** diff 的一行:+ 新增、- 刪除、@@ 區塊標頭、其他是脈絡 */
export type DiffLine = { kind: "add" | "del" | "hunk" | "ctx"; text: string };
export function diffLines(diff: string): DiffLine[] {
  return diff.split("\n").filter((l, i, all) => l !== "" || i < all.length - 1).map((l) =>
    l.startsWith("@@") ? { kind: "hunk", text: l } : l.startsWith("+") ? { kind: "add", text: l } : l.startsWith("-") ? { kind: "del", text: l } : { kind: "ctx", text: l });
}

/** 發佈確認框的說明:正式站的警語 + 要寫進網站的檔案(已經發佈成功的不重送) */
export function publishMessage(files: FileSummary[], isProduction: boolean, host: string): string {
  const pending = files.filter((f) => f.publish !== "ok");
  return (isProduction ? `這會直接改正式站(${host})的課程資料,學員立刻聽到新的旁白。\n` : `會寫進 ${host}。\n`) + pending.map((f) => `• ${shortPath(f.path)}`).join("\n");
}

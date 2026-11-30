// 開發進度的範例分頁(概覽、Pull Requests)用的跨分頁狀態、計算指標、小元件(原本在 sections/development/devShared.tsx)。
import { createContext, useContext } from "react";
import { Bar } from "../../components/ProgressBar";
import { SIcon } from "../../components/SIcon";
import { color } from "../../lib/color";
import { now, t } from "../../lib/format";
import { CHECK, WORK_TYPE, type CheckKey, type PullRequest, type Repository, type WorkItem, type WorkTypeKey } from "../../models";
import css from "../../sections/development/devShared.module.css";

/** 只有範例分頁用的狀態(原本是 DevModel 的欄位);其他(selectedIssue、setTab…)照舊用 useDev() */
export type SampleDevModel = {
  selectedPR?: number; setSelectedPR: (n?: number) => void;
  prRepoFilter?: string; setPrRepoFilter: (r?: string) => void;
  highlightedItem?: string; setHighlightedItem: (id?: string) => void;
  showPR: (id: number) => void; showRepoPRs: (repo: string) => void; showItem: (id: string) => void;
};
export const SampleDevCtx = createContext<SampleDevModel | null>(null);
export const useSampleDev = () => useContext(SampleDevCtx)!;

// MARK: - 指標

export const isActivePR = (pr: PullRequest) => pr.status !== "merged" && pr.status !== "closed";
export function sprintPoints(items: WorkItem[]) {
  const active = items.filter((i) => i.status !== "backlog");
  return { done: active.filter((i) => i.status === "done").reduce((a, i) => a + i.points, 0), total: active.reduce((a, i) => a + i.points, 0) };
}
export function cycleTimeHours(prs: PullRequest[]) {
  const m = prs.filter((p) => p.status === "merged");
  return m.length ? m.reduce((a, p) => a + (t(p.updatedAt) - t(p.createdAt)), 0) / m.length / 3600000 : undefined;
}
export function reviewWaitHours(prs: PullRequest[]) {
  const w = prs.filter((p) => p.status === "open");
  return w.length ? w.reduce((a, p) => a + (now() - t(p.createdAt)), 0) / w.length / 3600000 : undefined;
}
export const aiShare = (prs: PullRequest[]) => (prs.length ? prs.filter((p) => p.author.kind === "ai").length / prs.length : undefined);
export const avgCoverage = (repos: Repository[]) => (repos.length ? repos.reduce((a, r) => a + r.coverage, 0) / repos.length : undefined);
export function hours(h?: number) {
  if (h == null) return "—";
  if (h < 1) return `${Math.trunc(h * 60)} 分`;
  if (h < 48) return `${h.toFixed(1)} 小時`;
  return `${(h / 24).toFixed(1)} 天`;
}
export function age(iso: string) {
  const s = (now() - t(iso)) / 1000;
  if (s < 3600) return `${Math.max(1, Math.trunc(s / 60))} 分`;
  if (s < 86400) return `${Math.trunc(s / 3600)} 小時`;
  return `${Math.trunc(s / 86400)} 天`;
}

// MARK: - 小元件

export function ChecksIcon({ s: key, showLabel }: { s: CheckKey; showLabel?: boolean }) {
  const m = CHECK[key] ?? CHECK.pending;
  return <span className="row gap4" title={`檢查:${m.label}`} style={{ color: color(m.color) }}><SIcon name={m.icon} color={m.color} />{showLabel && m.label}</span>;
}

export function DiffStat({ a, d }: { a: number; d: number }) {
  return <span className={"row gap6 num " + css.diff}><span className={css.green}>+{a}</span><span className={"c-red"}>−{d}</span></span>;
}

/** 覆蓋率條:越高越好 */
export function CoverageBar({ value }: { value: number }) {
  const c = value >= 80 ? "green" : value >= 60 ? "orange" : "red";
  return (
    <div className={"row gap8 " + css.fullWidth}>
      <Bar value={value / 100} c={c} />
      <span className={"caption muted num " + css.coverage}>{value.toFixed(0)}%</span>
    </div>
  );
}

export function TypeTag({ type }: { type: WorkTypeKey }) {
  const m = WORK_TYPE[type];
  return <span className="row gap4 caption muted"><span className={css.typeSwatch} style={{ background: color(m?.color) }} />{m?.label ?? type}</span>;
}

export function VulnLabel({ count, big }: { count: number; big?: boolean }) {
  const bigCls = big ? " " + css.vulnBig : "";
  if (count === 0) return <span className={"row gap4 num " + css.green + bigCls}><SIcon name="checkmark.shield" color="green" />0</span>;
  const c = count >= 3 ? "red" : "orange";
  return <span className={"row gap4 num " + css[c] + bigCls}><SIcon name="exclamationmark.shield.fill" color={c} />{count}</span>;
}

export function DetailSection({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className={css.detailSection}>
      <div className={"muted " + css.bold}>{title}</div>
      {children}
    </div>
  );
}

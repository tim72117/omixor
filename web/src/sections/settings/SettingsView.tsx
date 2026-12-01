// 設定:組織、成員、功能(組織層的功能開關)、整合(MCP)、程式碼倉庫、帳號、認證與稽核紀錄(伺服器管理員)(Swift 的 SettingsView)
// 沒有後端的分頁(連線、AI 治理、團隊)與其他只有範例資料的區塊在 samples/settings/。
// 打開哪個分頁記在 localStorage(PANE_KEY);其他頁用 navigate 帶 focusId = 分頁 id 跳過來,例如開發進度的「前往設定」帶 "repos"。
import { useEffect } from "react";
import { Icon } from "../../components/Icon";
import { Segmented } from "../../components/Segmented";
import { useStored } from "../../lib/hooks";
import { useFeatures } from "../../features";
import { backendHas } from "../../server/scope";
import type { SectionProps } from "../index";
import { Form } from "./form";
import css from "./settings.module.css";
import { SettingsAudit } from "./SettingsAudit";
import { SettingsAuth } from "./SettingsAuth";
import { SettingsFeatures } from "./SettingsFeatures";
import { SettingsIntegrations } from "./SettingsIntegrations";
import { SettingsMembers } from "./SettingsMembers";
import { SettingsOrgs } from "./SettingsOrgs";
import { SettingsRepos } from "./SettingsRepos";
import { SettingsUsers } from "./SettingsUsers";

export type Pane = "orgs" | "members" | "features" | "integrations" | "repos" | "users" | "auth" | "audit";
const PANES: { id: Pane; title: string; icon: string }[] = [
  { id: "orgs", title: "組織", icon: "building.2" }, { id: "members", title: "成員", icon: "person.2" }, { id: "features", title: "功能", icon: "switch.2" }, { id: "integrations", title: "整合", icon: "puzzlepiece.extension" },
  { id: "repos", title: "程式碼倉庫", icon: "chevron.left.forwardslash.chevron.right" },
  { id: "users", title: "帳號", icon: "person.crop.circle" }, { id: "auth", title: "認證", icon: "person.badge.key" }, { id: "audit", title: "稽核紀錄", icon: "list.bullet.clipboard" },
];
export const PANE_KEY = "omixor.settings.pane";

/** 屬於選用模組的設定頁(後端沒編進該模組時不顯示,見 features.ts 的 hasModule) */
const PANE_MODULE: Partial<Record<Pane, string>> = { repos: "integrations" };

export default function SettingsView({ focusId, clearFocus }: SectionProps) {
  const [stored, setPane] = useStored<Pane>(PANE_KEY, "integrations");
  const { hasModule } = useFeatures();
  // 只有部分設定頁有後端(capabilities.tabs.settings;伺服器管理員專用的頁只列給管理員,server/webroutes.go 的 serverAdminWebCaps)
  const panes = PANES.filter((p) => backendHas("settings." + p.id) && (!PANE_MODULE[p.id] || hasModule(PANE_MODULE[p.id]!)));
  const pane: Pane = panes.some((p) => p.id === stored) ? stored : panes.some((p) => p.id === "integrations") ? "integrations" : panes[0]?.id ?? "integrations";
  useEffect(() => {
    if (!focusId) return;
    if (panes.some((p) => p.id === focusId)) setPane(focusId as Pane);
    clearFocus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId]);
  return (
    <div className={"col " + css.page}>
      <div className={"row " + css.paneBar}>
        <div className={"tabscroll " + css.paneTabs}>
          <Segmented value={pane} onChange={setPane} options={panes.map((p) => ({ value: p.id, label: <span className={"row gap4 " + css.paneTab}><Icon name={p.icon} size={12} />{p.title}</span> }))} />
        </div>
      </div>
      <div className={"col " + css.page}>
        {pane === "orgs" && <SettingsOrgs />}
        {pane === "members" && <Form><SettingsMembers /></Form>}
        {pane === "features" && <SettingsFeatures />}
        {pane === "integrations" && <SettingsIntegrations />}
        {pane === "repos" && <SettingsRepos />}
        {pane === "users" && <SettingsUsers />}
        {pane === "auth" && <SettingsAuth />}
        {pane === "audit" && <SettingsAudit />}
      </div>
    </div>
  );
}

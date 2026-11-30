// 設定 › 程式碼倉庫:GitHub 與 GitLab 的組織憑證狀態與追蹤的 repo / 專案。
// 資料在 開發進度 › Repositories(兩個平台的 repo 一起列,只看資料:PR/MR、Actions/Pipeline);那裡沒設定好時用「前往設定」
// 跳到這裡(focusId "repos"),這裡用「前往 開發進度 › Repositories」跳回去(focusId "repos")。
// GitHub 的元件在這個檔;GitLab 的在 gitlab/gitlabSettings.tsx。
// 資料:view github、view gitlab;動作:github_add_repo、github_remove_repo、gitlab_*。
import { useState } from "react";
import { action, useView } from "../../api";
import { ErrorText } from "../../components/ErrorText";
import { SIcon } from "../../components/SIcon";
import { useAct } from "../../components/Toast";
import { go } from "../../lib/nav";
import { GitLabProjects, InsecureBanner, ServerCard } from "../../gitlab/gitlabSettings";
import type { GitLabView } from "../../gitlab/GitLabTab";
import type { GitHubView } from "../development/DevGitHubTab";
import { Form, Row, Section } from "./form";
import css from "./settings.module.css";
import { useFeatures } from "../../features";
import { OrgCredentialRow } from "./OrgCredential";
import { OrgLogin } from "./OrgLogin";
import type { ConnectView } from "../../server/connect";

const openURL = (u: string) => u && window.open(u, "_blank", "noopener");

export function SettingsRepos() {
  return (
    <Form>
      <ReposLink />
      <GitHubPane />
      <GitLabPane />
    </Form>
  );
}

/** 前往 開發進度 › Repositories(頁面或分頁關掉時不顯示) */
function ReposLink() {
  const flags = useFeatures();
  if (!flags.visible("development") || !flags.enabled("development.repos")) return null;
  return (
    <div className={"row gap8 " + css.end}>
      <span className="caption muted">追蹤中 repo 的 PR/MR 與 Actions/Pipeline 在開發進度看</span>
      <button className="btn" onClick={() => go("development", "repos")}><SIcon name="shippingbox" size={12} />前往 開發進度 › Repositories</button>
    </div>
  );
}

// MARK: - GitHub

/** 憑證是組織的,這裡只看狀態(OrgCredentialRow);追蹤的 repo 照常 */
function GitHubPane() {
  const [gh, err] = useView<GitHubView & ConnectView>("github", ["connections"]);
  return (
    <>
      <Section header="GitHub" icon="chevron.left.forwardslash.chevron.right"
        footer="omixor 只讀 GitHub:看追蹤中 repo 的 Actions 執行與開著的 PR,不會開 PR、留言或重跑。資料在 開發進度 › Repositories。">
        {!gh ? <Row><span className="muted">{err ?? "讀取中…"}</span></Row> : <>
          <OrgCredentialRow cred={gh.orgCredential} canEdit={gh.canEdit} />
          <OrgLogin kind="github" connect={gh} canEdit={gh.canEdit} />
        </>}
      </Section>
      <ErrorText>{gh ? err : undefined}</ErrorText>
      {gh && <GitHubRepos gh={gh} />}
    </>
  );
}

/** 追蹤的 repo:清單(在 GitHub 打開、停止追蹤)與新增。repo 清單是組織的設定。 */
function GitHubRepos({ gh }: { gh: GitHubView }) {
  const [newRepo, setNewRepo] = useState("");
  const [repoError, setRepoError] = useState<string>();
  const { run, toastEl } = useAct();
  const repos = gh.settings?.repos ?? [];
  const editable = gh.canEdit !== false; // 只有組織管理員能改組織設定
  const addRepo = async () => {
    try {
      await action("github_add_repo", { repo: newRepo.trim() });
      setNewRepo(""); setRepoError(undefined);
      action("github_refresh").catch(() => undefined);
    } catch (e: any) { setRepoError(String(e?.message ?? e)); }
  };
  return (
    <Section header="追蹤的 repo" icon="shippingbox" footer="輸入 owner/name(例如 tim72117/evoleap)。追蹤的 repo 是組織的設定,組織內的人都會看到,只有組織管理員能改。">
      {repos.length === 0 && <Row><span className="muted">還沒追蹤任何 repo</span></Row>}
      {repos.map((r) => (
        <Row key={r}>
          <SIcon name="shippingbox" size={13} className="muted" />
          <span className="grow ellipsis">{r}</span>
          <button className="btn small link" onClick={() => openURL(`https://github.com/${r}`)}>在 GitHub 打開</button>
          {editable && <button className="btn small danger" onClick={() => run(() => action("github_remove_repo", { repo: r }))}>停止追蹤</button>}
        </Row>
      ))}
      {editable && <Row>
        <input className="input grow" placeholder="owner/name" value={newRepo} onChange={(e) => setNewRepo(e.target.value)} onKeyDown={(e) => e.key === "Enter" && !e.nativeEvent.isComposing && newRepo.trim() && addRepo()} />
        <button className="btn" disabled={!newRepo.trim()} onClick={addRepo}>加入</button>
      </Row>}
      {repoError && <Row><span className={"caption " + css.dangerRed}>{repoError}</span></Row>}
      {!repoError && gh.settingsError && <Row><span className={"caption c-warn"}>組織設定:{gh.settingsError}</span></Row>}
      {toastEl}
    </Section>
  );
}

// MARK: - GitLab

function GitLabPane() {
  const [gl, err] = useView<GitLabView & ConnectView>("gitlab", ["connections"]);
  return (
    <>
      <Section header="GitLab(公司自架)" icon="chevron.left.forwardslash.chevron.right"
        footer="omixor 只讀 GitLab:看追蹤中專案的 Pipelines 與開著的 Merge Requests,不會開 MR、留言或重跑 pipeline。資料在 開發進度 › Repositories。">
        {!gl ? <Row><span className="muted">{err ?? "讀取中…"}</span></Row> : <>
          <OrgCredentialRow cred={gl.orgCredential} canEdit={gl.canEdit} />
          <OrgLogin kind="gitlab" connect={gl} canEdit={gl.canEdit} gitlabBase={gl.baseURL} />
        </>}
      </Section>
      <ErrorText>{gl ? err : undefined}</ErrorText>
      {gl && (
        <>
          <InsecureBanner gl={gl} />
          {/* key:伺服器設定從後端更新時重設表單;只有組織管理員能改網址 */}
          {gl.canEdit === false
            ? <Section header="GitLab 伺服器"><Row><span className="mono">{gl.baseURL || "還沒設定"}</span></Row></Section>
            : <ServerCard key={gl.baseURL} gl={gl} />}
          <GitLabProjects gl={gl} />
        </>
      )}
    </>
  );
}

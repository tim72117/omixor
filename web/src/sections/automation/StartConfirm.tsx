// 網頁「開始」的確認框:把會進到執行裡的任務、相關內容與角色定義整份列出來(可捲動,不截斷)。
// 送出的指令帶著畫面上這一份的 digest;之後改過,server 或那台電腦會擋下來。
import { useEffect, useState } from "react";
import { action } from "../../api";
import { ErrorText } from "../../components/ErrorText";
import { Modal } from "../../components/Modal";
import type { RunnerSettingsView, TaskPreview } from "../../models";
import css from "./automation.module.css";
import { hasHidden, partHeading, partText, roleNotice, roleSections, startBlocked } from "./startModel";
import { holdReason } from "./runLogModel";

type Loaded = { preview: TaskPreview; settings: RunnerSettingsView };

export function StartConfirm({ runnerId, runnerName, taskId, reason, onClose, onStart }: {
  runnerId: string; runnerName: string; taskId: string; reason?: string; onClose: () => void; onStart: (digest: string) => void;
}) {
  // 開啟時讀一次就固定:看到的和送出的 digest 是同一份
  const [loaded, setLoaded] = useState<Loaded>();
  const [error, setError] = useState<string>();
  useEffect(() => {
    let live = true;
    Promise.all([action<TaskPreview>("runner_task_preview", { taskId }), action<RunnerSettingsView>("runner_settings", { runner: runnerId })])
      .then(([preview, settings]) => live && setLoaded({ preview, settings }))
      .catch((e) => live && setError(String(e?.message ?? e)));
    return () => { live = false; };
  }, [runnerId, taskId]);
  const blocked = loaded ? startBlocked(loaded.preview) : "";
  return (
    <Modal open onClose={onClose} title={`在「${runnerName}」啟動 ${taskId}?`} width={680}>
      <div className="muted">那台電腦會用它自己的設定(含工作資料夾與 Bash)啟動 Claude Code 處理這個任務。</div>
      {reason && <div className="muted">沒有自動執行的原因:{holdReason(reason)}</div>}
      <ErrorText>{error}</ErrorText>
      {loaded ? <Body {...loaded} /> : !error && <div className="muted">讀取內容中…</div>}
      <ErrorText>{blocked}</ErrorText>
      <div className="row gap8" style={{ justifyContent: "flex-end" }}>
        <button className="btn" onClick={onClose}>取消</button>
        <button className="btn primary" disabled={!loaded || !!blocked} onClick={() => loaded && onStart(loaded.preview.digest)}>啟動</button>
      </div>
    </Modal>
  );
}

function Body({ preview, settings }: Loaded) {
  const notice = roleNotice(settings.agents ?? [], preview.agent.id, preview.roleDigest);
  return (
    <>
      {notice && <div className={notice.elevated ? css.danger : "muted"} role="alert">{notice.text}</div>}
      {hasHidden(preview.parts) && <div className={css.danger}>有些相關內容你沒有權限看,執行時能碰檔案的角色也讀不到它們。</div>}
      <div className={"col gap8 " + css.confirmScroll} tabIndex={0}>
        <div className={css.strong}>任務與相關內容</div>
        {preview.parts.map((p, i) => <Section key={i} heading={partHeading(p)} text={partText(p)} />)}
        <div className={css.strong}>角色定義</div>
        {roleSections(preview).map((s, i) => <Section key={i} heading={s.heading} text={s.text} />)}
      </div>
    </>
  );
}

function Section({ heading, text }: { heading: string; text: string }) {
  return (
    <div>
      <div className="caption muted">{heading}</div>
      <div className={css.confirmText}>{text}</div>
    </div>
  );
}

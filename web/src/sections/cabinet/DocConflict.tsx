// 存檔版本衝突的提示:說明、看最新版本、確認後用自己的內容覆蓋。打的內容留在上面的編輯框
import { useState } from "react";
import { Modal } from "../../components/Modal";
import { relative } from "../../lib/format";
import type { DocContent } from "../../server/cabinet";
import css from "./cabinet.module.css";

export function DocConflict({ latest, busy, onOverwrite }: { latest: DocContent; busy: boolean; onOverwrite: () => void }) {
  const [showing, setShowing] = useState(false);
  const [confirming, setConfirming] = useState(false);
  return (
    <div className={"col gap8 " + css.conflict} role="alert">
      <span className={css.orange}>沒有儲存:你編輯的期間,這份文件已經被別人(或 AI)改過。你打的內容還在編輯框裡。</span>
      <span className="caption muted">可以先看最新版本,把要保留的部分併進編輯框,再用你的內容覆蓋;按「取消」則放棄你的修改。</span>
      <div className="row gap8 wrap">
        <button className="btn" onClick={() => setShowing(!showing)}>{showing ? "收起最新版本" : "查看最新版本"}</button>
        <button className="btn danger" disabled={busy} onClick={() => setConfirming(true)}>用我的內容覆蓋…</button>
      </div>
      {showing && (
        <div className="col gap4">
          <span className="caption muted">最新版本:{latest.title}({relative(latest.updatedAt)})</span>
          <pre className={"mono " + css.latest}>{latest.body || "(沒有內文)"}</pre>
        </div>
      )}
      <Modal open={confirming} onClose={() => setConfirming(false)} width={420} title="覆蓋最新版本?">
        <span>別人剛才做的修改,會被你編輯框裡的內容取代。</span>
        <div className={"row gap8 " + css.end}>
          <button className="btn" onClick={() => setConfirming(false)}>先不要</button>
          <button className="btn red" disabled={busy} onClick={() => { setConfirming(false); onOverwrite(); }}>覆蓋</button>
        </div>
      </Modal>
    </div>
  );
}

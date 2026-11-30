// 組織憑證的寫入(組織管理員;omixor server 的畫面用):write-only 的輸入框 + 重新驗證 + 移除。
// GitHub、GitLab 貼個人存取權杖(PAT),GCP 貼或選服務帳戶金鑰(JSON);plugin 的種類照它登記的欄位與提示。
// 輸入不預填、不回顯(存好後只看得到最後 4 碼與帳號),送出時立刻清空(失敗要重貼);送出前核心會先向平台驗證,驗證不過不存。
// 動作:org_credential_set、org_credential_test、org_credential_delete(web/src/server/credentials.ts)。
import { useState, type ChangeEvent } from "react";
import { action } from "../../api";
import { useConfirm } from "../../components/Confirm";
import { useToast } from "../../components/Toast";
import { credentialErrorText, credentialField, credentialInputLabel, credentialLabel, credentialPlaceholder, type OrgCredential } from "../../server/credentials";
import { Row } from "./form";
import css from "./settings.module.css";

export function OrgCredentialForm({ cred }: { cred: OrgCredential }) {
  const field = credentialField(cred.kind);
  const json = field === "serviceAccountJson";
  const kindLabel = credentialLabel(cred.kind);
  const [secret, setSecret] = useState("");
  const [fileName, setFileName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [toastEl, toast] = useToast();
  const [confirmEl, ask] = useConfirm();

  const run = async (name: string, args: Record<string, unknown>, ok: string) => {
    setBusy(true);
    setError(undefined);
    try {
      await action(name, args);
      toast(ok);
    } catch (e) {
      setError(credentialErrorText(e));
    } finally {
      setBusy(false);
    }
  };
  const save = () => {
    const value = secret;
    setSecret(""); // 送出就清掉,不留在畫面狀態
    setFileName("");
    void run("org_credential_set", { kind: cred.kind, [field]: value }, "已驗證並儲存");
  };
  const pickFile = async (e: ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0];
    e.target.value = "";
    if (!f) return;
    if (f.size > 16 * 1024) { setError("檔案太大,應該在 16 KiB 以內"); return; }
    setError(undefined);
    setSecret(await f.text());
    setFileName(f.name);
  };
  const oauth = cred.method === "oauth";
  const removeLabel = oauth ? "中斷連線" : "移除";
  const remove = () => ask({
    title: oauth ? `中斷 ${kindLabel} 連線?` : `移除 ${kindLabel} 憑證?`,
    message: oauth
      ? `會刪除存著的授權並向 ${kindLabel} 撤銷;整個組織都不能再讀 ${kindLabel} 的資料,要重新登入授權或貼上憑證才能恢復。`
      : `移除後整個組織都不能再讀 ${kindLabel} 的資料,要重新貼上憑證才能恢復。`,
    buttons: [{ label: removeLabel, danger: true, onClick: () => void run("org_credential_delete", { kind: cred.kind }, oauth ? "已中斷連線" : "已移除") }],
  });

  return (
    <>
      <Row label={cred.configured ? "更換憑證" : "設定憑證"} sub={credentialInputLabel(cred.kind)} alignTop>
        <div className="col grow gap6">
          {json
            ? <textarea className={"input " + css.secretArea} placeholder={credentialPlaceholder(cred.kind)} value={secret} spellCheck={false} autoComplete="off" onChange={(e) => setSecret(e.target.value)} />
            : <input className="input" type="password" placeholder="貼上 token(不會顯示)" value={secret} spellCheck={false} autoComplete="new-password" onChange={(e) => setSecret(e.target.value)} />}
          <div className="row gap8 wrap">
            <button className="btn" disabled={busy || !secret.trim()} onClick={save}>{busy ? "驗證中…" : "驗證並儲存"}</button>
            {json && <label className="btn">選擇 JSON 檔<input type="file" accept=".json,application/json" hidden onChange={pickFile} /></label>}
            {fileName && <span className="caption muted">已選 {fileName}</span>}
            {cred.configured && <button className="btn" disabled={busy} onClick={() => void run("org_credential_test", { kind: cred.kind }, "已重新驗證")}>重新驗證</button>}
            {cred.configured && <button className="btn danger" disabled={busy} onClick={remove}>{removeLabel}</button>}
          </div>
          {error && <span className={"caption " + css.dangerRed}>{error}</span>}
        </div>
      </Row>
      <Row><span className="caption muted">送出前會先向{kindLabel}驗證,驗證不過不會儲存。存好之後只顯示最後 4 碼與帳號,任何人(包含管理員)都讀不回憑證。</span></Row>
      {toastEl}
      {confirmEl}
    </>
  );
}

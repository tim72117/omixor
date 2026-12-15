// 組織的整合憑證狀態列(omixor server 的畫面用):GitHub、GitLab、GCP 的憑證存在組織(核心加密存放)。
// 所有成員看得到狀態:有沒有設定、帳號、提示(token 的最後幾碼)、上次驗證的時間與錯誤;組織管理員另外有 write-only 的輸入、重新驗證與移除(OrgCredentialForm)。
// console(每台自己的鑰匙圈與 OAuth)不用這個,用各平台自己的連線設定。
import { Row } from "./form";
import { OrgCredentialForm } from "./OrgCredentialForm";
import { SIcon } from "../../components/SIcon";
import { relative } from "../../lib/format";
import { CONNECT_PLATFORM, type ConnectKind } from "../../server/connect";
import type { OrgCredential } from "../../server/credentials";

export type { OrgCredential };

/** note:沒有組織憑證也能用時的說明(例如 GCP 用伺服器的身分) */
export function OrgCredentialRow({ cred, canEdit, note }: { cred?: OrgCredential; canEdit?: boolean; note?: string }) {
  if (!cred) return null;
  const ok = cred.configured;
  const platform = cred.method === "oauth" ? CONNECT_PLATFORM[cred.kind as ConnectKind] : undefined;
  return (
    <>
      <Row>
        <SIcon name={ok ? "person.crop.circle.badge.checkmark" : "person.crop.circle"} color={ok ? "green" : undefined} className={ok ? undefined : "muted"} />
        <div className="col grow">
          <span className={ok ? undefined : "muted"}>{ok ? cred.account || "已設定組織憑證" : note ?? "組織還沒設定憑證"}</span>
          {ok && (
            <span className="caption muted">
              {[cred.hint && `憑證 ${cred.hint}`, cred.checkedAt && `上次驗證 ${relative(cred.checkedAt)}`].filter(Boolean).join(" · ")}
            </span>
          )}
          {platform && <span className="caption muted">由這個帳號用 {platform} 登入授權;組織成員看得到這個帳號看得到的內容。</span>}
          {cred.needsReauth && <span className={"caption c-warn"}>需要重新授權:授權已失效或被撤銷,請組織管理員重新用 {platform} 登入。</span>}
          {cred.checkError && !cred.needsReauth && <span className={"caption c-warn"}>驗證失敗:{cred.checkError}</span>}
        </div>
      </Row>
      {canEdit && <OrgCredentialForm cred={cred} />}
      {!canEdit && !ok && <Row><span className="caption muted">請洽組織管理員設定。</span></Row>}
    </>
  );
}

/** 網址欄下面的提示:核心在網址換主機(scheme、主機、port)時會刪掉已存的權杖 */
export function HostChangeHint({ what = "已存的權杖" }: { what?: string }) {
  return <div className="caption muted">換到別的主機後,{what}會刪除,需重新設定。</div>;
}

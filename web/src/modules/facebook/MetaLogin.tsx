// 「使用 Meta 登入」(只有組織管理員看得到;後端 core/modules/facebook/login.go):Meta 應用程式憑證 → 整頁導去 Meta 授權 →
// 回來後(網址帶 fb_connect=ok|denied|expired)按「完成連線」才換權杖、取代目前的專頁權杖。權杖與 App secret 都不會到畫面上。
import { Banner } from "../../components/Callout";
import { OrgCredentialRow } from "../../sections/settings/OrgCredential";
import { Section } from "../../sections/settings/form";
import { useConnectFlow } from "../../sections/settings/useConnectFlow";
import { finishFacebookConnect, startFacebookConnect } from "./api";
import { CONNECT_PARAM, connectErrorText, metaDialogUrl, type FacebookView } from "./model";
import css from "./facebook.module.css";

export function MetaLogin({ v }: { v: FacebookView }) {
  const { result, busy, error, start, finish } = useConnectFlow({ param: CONNECT_PARAM, start: startFacebookConnect, finish: finishFacebookConnect, checkURL: metaDialogUrl });
  const login = v.login;
  if (!login) return null;
  const failed = connectErrorText(result);
  return (
    <Section header="使用 Meta 登入(取得專頁權杖)">
      <div className={"col gap8 " + css.pad12}>
        {!login.available ? (
          <span className="caption muted">伺服器沒有設定對外網址(OMIXOR_PUBLIC_URL),不能用 Meta 登入;仍可直接貼上權杖。</span>
        ) : (
          <span className="caption muted">
            先在自己的 Meta 應用程式加入 Facebook Login,把這個網址填進「Valid OAuth Redirect URIs」:
            <span className={[css.code, css.uri, css.selectable].join(" ")}>{login.redirectUri}</span>,再把 App ID 與 App secret 存在下面。
          </span>
        )}
      </div>
      <OrgCredentialRow cred={v.appCredential} canEdit={v.canEdit} note="組織還沒設定 Meta 應用程式" />
      {login.available && (
        <div className={"col gap8 " + css.pad12}>
          {failed && <Banner>{failed}</Banner>}
          {error && <Banner>{error}</Banner>}
          {login.pending && <span>Meta 已授權。完成連線會用這次取得的專頁權杖<b>取代</b>目前存的全部權杖。</span>}
          <div className="row gap8 wrap">
            {login.pending && <button className="btn primary" disabled={busy} onClick={() => void finish()}>完成連線</button>}
            <button className="btn" disabled={busy || !v.appCredential.configured} onClick={() => void start()}>{login.pending ? "重新登入" : "使用 Meta 登入"}</button>
          </div>
        </div>
      )}
    </Section>
  );
}

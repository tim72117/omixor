// 「使用 GitHub / GitLab / Google 登入」(只有組織管理員看得到;後端 core/modules/integrations/oauth_connect.go):
// 組織自己註冊的應用程式(client id、secret,write-only)→ 整頁導去平台授權 → 回來後按「完成連線」才換權杖、取代目前的憑證。
// 貼 token / 金鑰的做法照舊(OrgCredentialForm)。權杖與 client secret 都不會到畫面上。
import { useState } from "react";
import { useRun } from "../../api";
import { Banner } from "../../components/Callout";
import { useConfirm } from "../../components/Confirm";
import { appCredentialJSON, appKind, authorizeURL, CONNECT_PLATFORM, connectParam, connectResultText, finishConnect, startConnect, type ConnectKind, type ConnectView } from "../../server/connect";
import { deleteCredential, setCredential } from "../../server/credentials";
import { Row } from "./form";
import { useConnectFlow } from "./useConnectFlow";
import css from "./settings.module.css";

const APP_HINT: Record<ConnectKind, string> = {
  github: "在 GitHub 註冊一個 GitHub App(不是 OAuth App):Repository permissions 只開 Actions、Checks、Pull requests、Metadata 的 Read-only,保持「Expire user authorization tokens」開啟,並安裝到要讀的 repo。",
  gitlab: "在 GitLab 註冊一個 Application:勾 Confidential,scope 只勾 read_api。",
  gcp: "在 Google Cloud Console 建立「網頁應用程式」OAuth 用戶端,啟用 Cloud Run Admin、Cloud Logging、Cloud Monitoring API。",
};

type Props = { kind: ConnectKind; connect: ConnectView; canEdit?: boolean; gitlabBase?: string };

export function OrgLogin({ kind, connect, canEdit, gitlabBase }: Props) {
  const platform = CONNECT_PLATFORM[kind];
  const flow = useConnectFlow({
    param: connectParam(kind), start: () => startConnect(kind), finish: () => finishConnect(kind),
    checkURL: (url) => authorizeURL(kind, url, gitlabBase),
  });
  const { login, appCredential: app } = connect;
  if (canEdit === false || !login) return null;
  const failed = connectResultText(platform, flow.result);
  return (
    <>
      <Row label={`使用 ${platform} 登入`} alignTop>
        <div className="col grow gap6">
          {!login.available ? (
            <span className="caption muted">伺服器沒有設定對外網址(OMIXOR_PUBLIC_URL),不能用 {platform} 登入;仍可直接貼上憑證。</span>
          ) : (
            <>
              <span className="caption muted">{APP_HINT[kind]}回呼網址(callback URL)填:<span className={"mono " + css.selectable + " " + css.wrapAll}>{login.redirectUri}</span></span>
              <span className="caption c-warn">授權後,組織成員在 omixor 看到的就是授權帳號看得到的內容,請用適當的帳號授權。</span>
              {failed && <Banner>{failed}</Banner>}
              {flow.error && <Banner>{flow.error}</Banner>}
              {login.pending && <span>{platform} 已授權。完成連線會用這次的授權<b>取代</b>目前存的憑證。</span>}
              <div className="row gap8 wrap">
                {login.pending && <button className="btn primary" disabled={flow.busy} onClick={() => void flow.finish()}>完成連線</button>}
                <button className="btn" disabled={flow.busy || !app?.configured} onClick={() => void flow.start()}>
                  {login.pending ? "重新登入" : `使用 ${platform} 登入`}
                </button>
              </div>
            </>
          )}
        </div>
      </Row>
      {login.available && <AppCredential kind={kind} account={app?.configured ? app.account ?? "已設定" : undefined} />}
    </>
  );
}

/** 應用程式的 client id 與 secret(write-only;只有網頁登入的組織管理員能改) */
function AppCredential({ kind, account }: { kind: ConnectKind; account?: string }) {
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [baseUrl, setBaseUrl] = useState("");
  const { busy, error, run } = useRun();
  const [confirmEl, ask] = useConfirm();
  const save = () => {
    const serviceAccountJson = appCredentialJSON(kind, clientId, clientSecret, baseUrl);
    setClientSecret(""); // 送出就清掉,不留在畫面狀態
    void run(async () => {
      await setCredential(appKind(kind), { serviceAccountJson });
      setClientId("");
    });
  };
  const remove = () => ask({
    title: `移除 ${CONNECT_PLATFORM[kind]} 應用程式?`,
    message: "移除後不能再登入授權,已授權的連線在權杖過期後會失效。要中斷連線請先移除上面的憑證。",
    buttons: [{ label: "移除", danger: true, onClick: () => void run(() => deleteCredential(appKind(kind))) }],
  });
  return (
    <Row label="登入用的應用程式" sub={account ?? "還沒設定"} alignTop>
      <div className="col grow gap6">
        <input className="input" placeholder="Client ID" value={clientId} spellCheck={false} autoComplete="off" onChange={(e) => setClientId(e.target.value)} />
        <input className="input" type="password" placeholder="Client secret(不會顯示)" value={clientSecret} spellCheck={false} autoComplete="new-password" onChange={(e) => setClientSecret(e.target.value)} />
        {kind === "gitlab" && <input className="input" placeholder="GitLab 網址(空白 = https://gitlab.com;要和下面的伺服器網址相同)" value={baseUrl} spellCheck={false} onChange={(e) => setBaseUrl(e.target.value)} />}
        <div className="row gap8 wrap">
          <button className="btn" disabled={busy || !clientId.trim() || !clientSecret.trim()} onClick={save}>{account ? "更換應用程式" : "儲存應用程式"}</button>
          {account && <button className="btn danger" disabled={busy} onClick={remove}>移除</button>}
        </div>
        {error && <span className={"caption " + css.dangerRed}>{error}</span>}
      </div>
      {confirmEl}
    </Row>
  );
}

// 設定 › 認證 › LDAP 登入設定(只有瀏覽器登入的伺服器管理員;規則在 core/service/ldap_settings*.go)。
// 服務帳號密碼只寫不讀:畫面只知道有沒有存。環境變數有指定時整區唯讀。
import { useState } from "react";
import { action, useRun, useView } from "../../api";
import { refreshAuth } from "../../auth/auth";
import { noticeIfSignedOut } from "../../auth/loginNotice";
import { AutoTextarea } from "../../components/AutoTextarea";
import { useConfirm } from "../../components/Confirm";
import { ErrorText } from "../../components/ErrorText";
import { Pill } from "../../components/Pill";
import { Segmented } from "../../components/Segmented";
import { dateTime } from "../../lib/format";
import type { LdapConfig, LdapSettingsView, LdapTestResult } from "../../server/admin";
import { Row, Section } from "./form";
import { LDAP_PRESETS, ldapDisableRequest, ldapDraft, ldapReauthReady, ldapRequest, ldapSaveRequest, ldapWarnings, needsBindPassword, type LdapDraft, type LdapMethod } from "./ldapForm";
import css from "./settings.module.css";

type TextKey = "url" | "bindDN" | "baseDN" | "userFilter" | "userDNTemplate" | "idAttr" | "nameAttr" | "mailAttr" | "requiredGroup" | "groupFilter" | "groupBaseDN" | "emailDomain";

export function SettingsLdap() {
  const [view, loadError] = useView<LdapSettingsView | null>("admin_ldap");
  const [notice, setNotice] = useState("");
  if (view === null) return null; // 這台伺服器沒有提供
  if (!view) {
    return <Section header="LDAP 登入設定" icon="person.badge.key">
      <Row>{loadError ? <ErrorText>{loadError}</ErrorText> : <span className="muted">載入中…</span>}</Row>
    </Section>;
  }
  // updatedAt 變了(存過)才用新的內容重建表單;定期重讀不能蓋掉正在編輯的欄位
  return <LdapEditor key={view.updatedAt ?? view.source} view={view} notice={notice} setNotice={setNotice} />;
}

const SIGNED_OUT = "已儲存,請重新登入";

function LdapEditor({ view, notice, setNotice }: { view: LdapSettingsView; notice: string; setNotice: (s: string) => void }) {
  const [draft, setDraft] = useState<LdapDraft>(() => ldapDraft(view));
  const [tested, setTested] = useState<LdapTestResult>();
  const { busy, error, run, setError } = useRun();
  const [dialog, confirm] = useConfirm();
  const ro = !view.editable;
  const c = draft.config;

  const edit = (patch: Partial<LdapDraft>) => { setDraft({ ...draft, ...patch }); setTested(undefined); setNotice(""); setError(undefined); };
  const set = (patch: Partial<LdapConfig>) => edit({ config: { ...c, ...patch } });

  const text = (label: string, key: TextKey, placeholder = "", sub?: string) => (
    <Row label={label} sub={sub}>
      <input className={"input mono " + css.w360} aria-label={label} value={c[key]} readOnly={ro} placeholder={ro ? "" : placeholder}
        onChange={(e) => set({ [key]: e.target.value })} />
    </Row>
  );
  const check = (label: string, key: "startTLS" | "insecureSkipVerify" | "trustMail", sub?: string) => (
    <Row label={label} sub={sub}>
      <input type="checkbox" aria-label={label} checked={c[key]} disabled={ro} onChange={(e) => set({ [key]: e.target.checked })} />
    </Row>
  );

  const test = () => run(async () => { setTested(undefined); setTested(await action<LdapTestResult>("ldap_settings_test", ldapRequest(draft))); });
  const save = () => run(async () => {
    setNotice("");
    await action("ldap_settings_save", ldapSaveRequest(draft));
    await noticeIfSignedOut(SIGNED_OUT, refreshAuth); // 自己是 LDAP 登入的話 session 已經撤銷,會回到登入頁
    setDraft({ ...draft, bindPassword: "", testPassword: "", currentPassword: "" });
    setNotice("已儲存並套用。用 LDAP 登入網頁版的人(可能包括你)要重新登入。");
  });
  const disable = () => run(async () => {
    setNotice("");
    await action("ldap_settings_save", ldapDisableRequest(draft));
    await noticeIfSignedOut(SIGNED_OUT, refreshAuth);
    setDraft({ ...draft, currentPassword: "" });
    setNotice("已停用 LDAP 登入。");
  });
  const askDisable = () => confirm({
    title: "停用 LDAP 登入?",
    message: "LDAP 帳號之後不能登入,已登入的瀏覽器要重新登入。設定與服務帳號密碼會保留,之後可以再啟用。",
    buttons: [{ label: "停用", danger: true, onClick: () => void disable() }],
  });

  const warnings = ldapWarnings(c);
  const needPassword = needsBindPassword(view, draft);
  const canTry = !busy && !!c.url.trim() && !!draft.testUsername.trim() && !!draft.testPassword && !needPassword;
  const confirmed = ldapReauthReady(view, draft);

  return (
    <>
      <Section header="LDAP 登入設定" icon="person.badge.key"
        footer={ro ? "由環境變數決定,畫面唯讀;要改請調整部署設定後重開伺服器。" : "儲存後立刻生效,不用重開伺服器。"}>
        <Row label="目前狀態">{view.active ? <Pill text="已啟用" color="green" /> : <Pill text="未啟用" />}</Row>
        {view.source === "env" && <Row label="來自環境變數" alignTop><span className="caption mono muted">{view.envVars.join("、")}</span></Row>}
        {view.problem && <Row><Pill text="存下的設定沒有生效" color="red" /><span className="caption grow">{view.problem}</span></Row>}
      </Section>

      <Section header="伺服器" icon="server.rack">
        {text("網址", "url", "ldaps://ldap.corp.example.com:636", "ldap://主機:389 或 ldaps://主機:636")}
        {check("StartTLS", "startTLS", "ldap:// 時先升級成加密連線(建議)")}
        {check("不驗證伺服器憑證", "insecureSkipVerify", "只能用在測試環境")}
        {view.source !== "env" && (
          <Row label="CA 憑證(PEM 內容)" sub="自簽憑證才需要,貼上 -----BEGIN CERTIFICATE----- 區塊;空白用系統的" alignTop>
            <AutoTextarea className={css.w360} monospace ariaLabel="CA 憑證" value={c.caCert} readOnly={ro} minRows={2} maxRows={8}
              onChange={(v) => set({ caCert: v })} />
          </Row>
        )}
        {warnings.map((w) => <Row key={w}><Pill text="警告" color="red" /><span className="caption grow">{w}</span></Row>)}
      </Section>

      <Section header="怎麼找到使用者" icon="magnifyingglass">
        <Row label="方式">
          {ro
            ? <span className="muted">{draft.method === "search" ? "服務帳號搜尋" : "直接用帳號組 DN"}</span>
            : <Segmented<LdapMethod> value={draft.method} onChange={(method) => edit({ method })}
                options={[{ value: "search", label: "服務帳號搜尋(建議)" }, { value: "direct", label: "直接用帳號組 DN" }]} />}
        </Row>
        {!ro && (
          <Row label="套用預設值">
            <button className="btn small" onClick={() => set(LDAP_PRESETS.openldap)}>OpenLDAP</button>
            <button className="btn small" onClick={() => set(LDAP_PRESETS.ad)}>Active Directory</button>
          </Row>
        )}
        {draft.method === "search" ? (
          <>
            {text("服務帳號 DN", "bindDN", "cn=omixor,ou=svc,dc=corp,dc=example,dc=com")}
            {!ro && (
              <Row label="服務帳號密碼" sub={view.hasBindPassword ? "已儲存(不會顯示);不改就留白" : "加密儲存,之後不會再顯示"}>
                <input className={"input " + css.w360} type="password" autoComplete="new-password" aria-label="服務帳號密碼"
                  value={draft.bindPassword} onChange={(e) => edit({ bindPassword: e.target.value })} />
              </Row>
            )}
            {!ro && needPassword && view.hasBindPassword && <Row><span className="caption muted">網址、TLS 設定或服務帳號 DN 改了,要重新輸入服務帳號密碼。</span></Row>}
            {!ro && !view.canStorePassword && <Row><Pill text="沒有設定 OMIXOR_SECRET_KEY" color="red" /><span className="caption grow">不能儲存服務帳號密碼,請先在部署設定加上金鑰。</span></Row>}
            {text("搜尋起點(Base DN)", "baseDN", "ou=people,dc=corp,dc=example,dc=com")}
            {text("使用者篩選", "userFilter", "(sAMAccountName=%s)", "%s 換成登入帳號")}
          </>
        ) : (
          <>
            {text("使用者 DN 範本", "userDNTemplate", "uid=%s,ou=people,dc=corp,dc=example,dc=com", "AD 可以寫 %s@corp.example.com")}
            {text("搜尋起點(讀名稱用,可留白)", "baseDN", "dc=corp,dc=example,dc=com")}
          </>
        )}
        {text("帳號屬性", "idAttr", "sAMAccountName")}
        {text("顯示名稱屬性", "nameAttr", "displayName")}
        {text("Email 屬性", "mailAttr", "mail")}
      </Section>

      <Section header="群組" icon="person.2" footer="群組 DN 留白表示不限制。">
        {text("允許登入的群組", "requiredGroup", "cn=ops,ou=groups,dc=corp,dc=example,dc=com")}
        {text("群組篩選", "groupFilter", "(|(member=%s)(uniqueMember=%s))", "%s 換成使用者 DN")}
        {text("群組搜尋起點", "groupBaseDN", "ou=groups,dc=corp,dc=example,dc=com", "空白用上面的搜尋起點")}
      </Section>

      <Section header="管理員與帳號" icon="key.horizontal" footer="名單上的帳號登入時升為伺服器管理員;從名單拿掉不會自動降級。">
        <Row label="管理員帳號名單" sub="逗號分隔,不分大小寫">
          <input className={"input mono " + css.w360} aria-label="管理員帳號名單" value={draft.admins} readOnly={ro} placeholder={ro ? "" : "alice, bob"}
            onChange={(e) => edit({ admins: e.target.value })} />
        </Row>
        {text("Email 網域", "emailDomain", "corp.example.com", "目錄沒有 mail 時用 帳號@網域")}
        {check("信任目錄的 mail", "trustMail", "事先用 email 加進組織的人第一次登入時自動對上;使用者改得動自己的 mail 就不要開")}
      </Section>

      {!ro && <LdapReauthSection view={view} draft={draft} set={(patch) => setDraft({ ...draft, ...patch })} />}

      {!ro && (
        <Section header="測試與儲存" icon="checkmark.circle"
          footer="啟用前要用這份設定登入成功,而且那個帳號存了之後是伺服器管理員,避免把自己鎖在外面。連續輸錯會鎖定帳號。">
          <Row label="測試帳號">
            <input className={"input " + css.w260} autoComplete="off" aria-label="測試帳號" value={draft.testUsername} onChange={(e) => edit({ testUsername: e.target.value })} />
          </Row>
          <Row label="測試密碼" sub="只用來測試,不會儲存">
            <input className={"input " + css.w260} type="password" autoComplete="new-password" aria-label="測試密碼" value={draft.testPassword} onChange={(e) => edit({ testPassword: e.target.value })} />
          </Row>
          <Row>
            <button className="btn small" disabled={!canTry} onClick={test}>測試登入</button>
            <button className="btn small primary" disabled={!canTry || !confirmed} onClick={save}>{busy ? "處理中…" : "儲存並啟用"}</button>
            {view.source === "stored" && view.config.enabled && <button className="btn small" disabled={busy || !confirmed} onClick={askDisable}>停用 LDAP</button>}
          </Row>
          {tested && (
            <Row>
              <Pill text={tested.ok ? "成功" : "失敗"} color={tested.ok ? "green" : "red"} />
              <span className="caption grow">
                {tested.message}
                {tested.ok && ` · ${tested.name || tested.account}${tested.email ? ` · ${tested.email}` : ""} · ${tested.admin ? "伺服器管理員" : "不是伺服器管理員(不能用這個帳號儲存)"}`}
              </span>
            </Row>
          )}
          {notice && <Row><span className="caption grow">{notice}</span></Row>}
          {error && <Row><ErrorText>{error}</ErrorText></Row>}
        </Section>
      )}
      {dialog}
    </>
  );
}

/** 儲存與停用前確認操作者本人(規則見 core/service/reauth.go) */
function LdapReauthSection({ view, draft, set }: { view: LdapSettingsView; draft: LdapDraft; set: (patch: Partial<LdapDraft>) => void }) {
  const r = view.reauth;
  return (
    <Section header="確認是你本人" icon="key.horizontal" footer="儲存與停用都要;只用來確認,不會儲存。">
      {r?.method === "password" ? (
        <>
          <Row label="你的登入帳號" sub="目錄用 email 等其他欄位登入時,改填登入時打的那個">
            <input className={"input " + css.w260} autoComplete="off" aria-label="你的登入帳號" value={draft.currentUsername} placeholder={r.account}
              onChange={(e) => set({ currentUsername: e.target.value })} />
          </Row>
          <Row label="你目前的密碼" sub="向目前生效的 LDAP 確認,不是向上面正在編輯的設定">
            <input className={"input " + css.w260} type="password" autoComplete="current-password" aria-label="你目前的密碼" value={draft.currentPassword}
              onChange={(e) => set({ currentPassword: e.target.value })} />
          </Row>
        </>
      ) : r?.method === "recentLogin" ? (
        <Row>
          <span className="caption grow">
            evoleap 帳號要剛登入才能儲存。{ldapReauthReady(view, draft)
              ? `這次登入可以做到 ${dateTime(r.until!)}。`
              : "這次登入已超過時間:請先登出,重新用 evoleap 登入,再回來填寫並儲存。"}
          </span>
        </Row>
      ) : (
        <Row><span className="caption grow">現在沒辦法確認你本人:請用 evoleap 登入的伺服器管理員操作,或在主機上設 OMIXOR_LDAP_URL。</span></Row>
      )}
    </Section>
  );
}

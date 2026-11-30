// 後端有哪些畫面:omixor server 的登入狀態帶 capabilities(server/webauth.go),只有列出來的頁面與分頁有後端,
// 其他一律不顯示。還沒讀到(登入前)時不擋。不依賴 React(contract/serverAdapter.test.ts)。

/** devTabs:開發進度的分頁;tabs:其他頁面有後端的分頁(沒列的頁面 = 分頁全部都有) */
export type Capabilities = { sections: string[]; devTabs: string[]; tabs?: Record<string, string[]> };

let caps: Capabilities | undefined;

export function setCapabilities(c: Capabilities | undefined) {
  caps = c;
}

/** 功能開關的 key(「頁面」或「頁面.分頁」)在這個後端有沒有 */
export function backendHas(key: string): boolean {
  if (!caps) return true;
  const [section, tab] = key.split(".");
  if (!caps.sections.includes(section)) return false;
  const tabs = section === "development" ? caps.devTabs : caps.tabs?.[section];
  return !tab || !tabs || tabs.includes(tab);
}

/** 開發進度的分頁(沒有功能開關的分頁也要過這裡) */
export const backendDevTabs = <T extends string>(tabs: T[]): T[] =>
  caps ? tabs.filter((t) => caps!.devTabs.includes(t)) : tabs;

const ATTACHMENT = /^\/api\/attachments\/([0-9a-f]{32}\.(png|jpg|gif|webp))$/;

/** 內文裡存的附件網址(/api/attachments/<id>)換成這個後端能直接顯示的網址;內容本身不改 */
export function attachmentSrc(src: string, org: string): string {
  const m = ATTACHMENT.exec(src);
  return caps && m && org ? `/api/web/orgs/${encodeURIComponent(org)}/attachments/${m[1]}` : src;
}

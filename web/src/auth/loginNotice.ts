// 登入頁要顯示的一句話(例如存了 LDAP 設定,自己的 session 被撤銷)。只放在記憶體,登入成功就清掉。
// 不依賴 React 與瀏覽器(測試在 contract/auth.test.ts)。

let notice = "";
const subs = new Set<() => void>();

export const loginNotice = () => notice;
export function setLoginNotice(text: string) {
  notice = text;
  subs.forEach((f) => f());
}
export function subscribeLoginNotice(f: () => void): () => void {
  subs.add(f);
  return () => void subs.delete(f);
}

/** 問一次登入狀態,真的被登出了才留話;問不到就不留 */
export async function noticeIfSignedOut(text: string, check: () => Promise<{ loggedIn: boolean }>): Promise<void> {
  const s = await check().catch(() => undefined);
  if (s && !s.loggedIn) setLoginNotice(text);
}

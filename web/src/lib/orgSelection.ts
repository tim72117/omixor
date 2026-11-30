// 每個人各自的目前組織:選擇存在瀏覽器(依使用者分開),server/adapter.ts 用它組 /api/orgs/{org}/…;伺服器不記。
// 分頁各自拿著載入時的值,切換的那個分頁重新載入。

const key = (user: string) => `omixor.org.${user}`;

let user = "";
let selected = "";

/** 登入者(要在發出任何組織資料的請求之前) */
export function setOrgUser(id: string) {
  if (id === user) return;
  user = id;
  try {
    selected = localStorage.getItem(key(id)) ?? "";
  } catch {
    selected = "";
  }
}

/** 記住這個人選的組織("" = 清掉,用伺服器的預設) */
export function selectOrg(id: string) {
  selected = id;
  if (!user) return;
  try {
    if (id) localStorage.setItem(key(user), id);
    else localStorage.removeItem(key(user));
  } catch {
    /* 存不了就只記在這個分頁 */
  }
}

export const selectedOrg = () => selected;

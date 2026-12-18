// 欄位縮小 / 展開:多欄畫面(文件櫃、Issue)每一欄各自一個按鈕,狀態各自獨立、記在瀏覽器。
import { useStored } from "../lib/hooks";
import { Icon } from "./Icon";
import { iconButtonClass } from "./IconButton";

/** 這一欄是不是縮小的(記在 localStorage);回傳 [縮小中, 切換] */
export function useCollapsed(key: string): [boolean, () => void] {
  const [collapsed, set] = useStored<boolean>(key, false);
  return [collapsed, () => set(!collapsed)];
}

/** 縮小 / 展開按鈕:側欄圖示(縮小與展開同一個,狀態看提示文字與 aria-expanded)。what 是這一欄的名稱,給提示文字用 */
export function ColumnToggle({ collapsed, onToggle, what }: { collapsed: boolean; onToggle: () => void; what: string }) {
  const label = collapsed ? `展開${what}` : `縮小${what}`;
  return (
    <button type="button" className={iconButtonClass.normal} title={label} aria-label={label} aria-expanded={!collapsed} onClick={onToggle}>
      <Icon name="sidebar.left" size={14} />
    </button>
  );
}

/** 縮小時用的短標題:前兩個字加省略符號 */
export function shortTitle(title: string): string {
  const chars = Array.from(title.trim());
  return chars.length <= 2 ? chars.join("") : chars.slice(0, 2).join("") + "…";
}

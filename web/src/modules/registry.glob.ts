// 正式畫面掃 modules/<id>/index.ts 登記 plugin(Vite 專用,contract 測試不 import 這個檔案)。
// 只有各資料夾很小的 index.ts 會一起載入;分頁元件在 index.ts 裡用 React.lazy,沒用到的不會下載。
import { setPlugins, type WebPlugin } from "./registry.ts";

const found = import.meta.glob<{ default: WebPlugin }>("./*/index.ts", { eager: true });
// 路徑排序:登記順序固定(分頁順序也固定)
setPlugins(Object.keys(found).sort().map((k) => found[k].default));

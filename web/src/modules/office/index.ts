// plugin office:標題列的 3D 辦公室入口(新分頁開後端外掛提供的檢視器)。後端模組 office(只在本機發行 omixor-local)。
// 移除:刪掉 modules/office/ 整個資料夾,不用改其他檔案。
import { lazy } from "react";
import type { WebPlugin } from "../registry.ts";
import { officeLink } from "./view.ts";

const plugin: WebPlugin = {
  id: "office",
  moduleId: "office",
  views: { office_link: (call) => officeLink(call) },
  toolbar: [lazy(() => import("./OfficeButton.tsx"))],
};

export default plugin;

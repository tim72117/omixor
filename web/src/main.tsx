// 第一個 import:先把舊的 ops.* localStorage 鍵搬到 omixor.*(其他模組載入時就會讀)
import "./legacyStorage";
// 登記 modules/<id>/ 的 plugin(要在畫面開始讀資料之前)
import "./modules/registry.glob";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { AuthGate } from "./auth/AuthGate";
import { OrgGate } from "./auth/OrgGate";
import "./styles.css";

// 先登入;沒有組織時先顯示「還沒有組織」,最後進主畫面
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <AuthGate>
      <OrgGate>
        <App />
      </OrgGate>
    </AuthGate>
  </StrictMode>,
);

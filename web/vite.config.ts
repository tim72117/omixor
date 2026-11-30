import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import { readFileSync } from "node:fs";
import { DOC_SCRIPT_FILE, docScript } from "./src/lib/docPage";

// 文件範本的轉換器只有 repo 的 templates/doc/ 這一份(mac 也用);Docker 建置要另外複製(server/Dockerfile)
const docRenderer = new URL("../templates/doc/docrender.js", import.meta.url);

/** 把文件 iframe 要執行的 script 另存一份,omixor server 依它設 CSP 雜湊(server/webui.go) */
const docFrameScript = (): Plugin => ({
  name: "omixor-doc-frame-script",
  apply: "build",
  generateBundle() {
    this.emitFile({ type: "asset", fileName: DOC_SCRIPT_FILE, source: docScript(readFileSync(docRenderer, "utf8")) });
  },
});

// 開發時:npm run dev(5173),/api 轉給本機開著的 omixor-server(預設 127.0.0.1:8080,見 README.md;別的位址用 OMIXOR_DEV_API_URL)
// OMIXOR_UI_BASE:畫面掛在哪個路徑。開發用預設 "/";omixor server 的映像建置時給 "/console/"(server/webui.go)
export default defineConfig({
  base: process.env.OMIXOR_UI_BASE || "/",
  plugins: [react(), docFrameScript()],
  server: {
    host: "127.0.0.1",
    fs: { allow: [".", "../templates/doc"] },
    proxy: { "/api": { target: process.env.OMIXOR_DEV_API_URL ?? "http://127.0.0.1:8080", changeOrigin: true } },
  },
  build: { outDir: "dist", emptyOutDir: true, chunkSizeWarningLimit: 2000 },
});

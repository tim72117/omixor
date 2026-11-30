// 有範本的文件:用核心給的範本和內文產生整頁 HTML,放進 sandbox 的 iframe(不能碰外層、不能連外),高度由頁面回報
import { useEffect, useMemo, useState } from "react";
import renderer from "../../../../templates/doc/docrender.js?raw";
import { buildDocPage, type DocPageTemplate } from "../../lib/docPage";
import css from "./cabinet.module.css";

export function DocFrame({ body, template }: { body: string; template: DocPageTemplate }) {
  const html = useMemo(() => buildDocPage(body, template, renderer), [body, template]);
  const [height, setHeight] = useState(400);
  const [frame, setFrame] = useState<HTMLIFrameElement | null>(null);
  useEffect(() => {
    const on = (e: MessageEvent) => {
      if (frame && e.source === frame.contentWindow && typeof e.data?.docHeight === "number") setHeight(Math.max(120, e.data.docHeight));
    };
    window.addEventListener("message", on);
    return () => window.removeEventListener("message", on);
  }, [frame]);
  return <iframe ref={setFrame} title="文件" sandbox="allow-scripts" srcDoc={html} className={css.frame} style={{ height }} />;
}

// 圖表區塊在沒有渲染後端(console 模式的 diagram_svg 404)時退回顯示原始描述;其他錯誤照常顯示
import { test } from "node:test";
import assert from "node:assert/strict";
import { renderUnavailable } from "../src/components/Diagram/missing.ts";
import { ApiError } from "../src/lib/http.ts";

test("404 = 這個後端沒有圖表渲染;其他失敗不是", () => {
  assert.equal(renderUnavailable(new ApiError("unknown action", 404)), true);
  for (const e of [new ApiError("不是這個組織的成員", 403), new ApiError("圖表渲染逾時", 503), new Error("network"), null, undefined, "x"]) {
    assert.equal(renderUnavailable(e), false, String(e));
  }
});

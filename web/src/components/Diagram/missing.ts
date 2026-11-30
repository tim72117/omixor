// 這個後端有沒有圖表渲染:console 的圖表渲染已搬到 omixor server(核心 POST /api/orgs/{org}/diagram/render),
// console 模式的 action diagram_svg 不存在(404)。不存在時圖表區塊改顯示原始描述,不當成錯誤。
// 其他失敗(描述有錯、逾時、網路)照常顯示錯誤。不依賴 React(contract/diagramMissing.test.ts)。

/** 這個失敗是「後端沒有這個動作」(404) */
export const renderUnavailable = (e: unknown): boolean => (e as { status?: number } | null)?.status === 404;

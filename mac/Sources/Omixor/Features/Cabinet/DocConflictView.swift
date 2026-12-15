import SwiftUI

/// 存檔版本衝突的提示(同網頁的 DocConflict):說明、看最新版本、確認後用自己的內容覆蓋。打的內容留在下面的編輯框
struct DocConflictView: View {
    let latest: CabinetDoc
    let disabled: Bool
    let onOverwrite: () -> Void
    @State private var showing = false
    @State private var confirming = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("沒有儲存:你編輯的期間,這份文件已經被別人(或 AI)改過。你打的內容還在編輯框裡。")
                .foregroundStyle(.orange)
            Text("可以先看最新版本,把要保留的部分併進編輯框,再用你的內容覆蓋;按「取消」則放棄你的修改。")
                .font(.caption).foregroundStyle(.secondary)
            HStack(spacing: 8) {
                Button(showing ? "收起最新版本" : "查看最新版本") { showing.toggle() }
                Button("用我的內容覆蓋…", role: .destructive) { confirming = true }.disabled(disabled)
            }
            if showing {
                HStack(spacing: 4) {
                    Text("最新版本:\(latest.title)")
                    Text(latest.updatedAt, format: .relative(presentation: .named))
                }
                .font(.caption).foregroundStyle(.secondary)
                ScrollView {
                    Text(latest.body.isEmpty ? "(沒有內文)" : latest.body)
                        .font(.system(size: 12, design: .monospaced)).textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading).padding(8)
                }
                .frame(maxHeight: 240)
                .inputBox()
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .confirmationDialog("覆蓋最新版本?", isPresented: $confirming, titleVisibility: .visible) {
            Button("覆蓋", role: .destructive, action: onOverwrite)
            Button("先不要", role: .cancel) {}
        } message: {
            Text("別人剛才做的修改,會被你編輯框裡的內容取代。")
        }
    }
}

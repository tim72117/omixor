import SwiftUI

/// App 裡能點開的連結只限 http、https、mailto(同 iOS 的 SafeLink)。
/// Markdown 來自 Issue、頻道、文件、角色回報這些別人或 AI 寫的內容:file://、omixor:// 與其他 scheme 不能一點就開檔案或別的 App
enum SafeLink {
    static let allowedSchemes: Set<String> = ["http", "https", "mailto"]

    static func isAllowed(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased() else { return false }
        return allowedSchemes.contains(scheme)
    }

    /// 文字裡的網址:允許的 scheme 才回傳 URL
    static func url(_ text: String) -> URL? {
        guard let u = URL(string: text.trimmingCharacters(in: .whitespacesAndNewlines)), isAllowed(u) else { return nil }
        return u
    }

    /// 行內 Markdown(粗體、斜體、連結、行內程式碼,保留換行);不允許的連結拿掉、只留文字。解析失敗顯示原文。
    /// 畫面上的 Markdown 一律用這個解析
    static func inlineMarkdown(_ s: String) -> AttributedString {
        var a = (try? AttributedString(markdown: s, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(s)
        for run in a.runs {
            if let url = run.link, !isAllowed(url) { a[run.range].link = nil }
        }
        return a
    }

    /// 第二道防線(掛在視窗根上,sheet 與面板繼承):就算有漏網的連結,也只打開允許的 scheme
    static let action = OpenURLAction { url in isAllowed(url) ? .systemAction : .discarded }
}

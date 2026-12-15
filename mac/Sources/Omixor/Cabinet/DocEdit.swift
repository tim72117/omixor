import Foundation

// 文件編輯的存檔與版本衝突(同網頁的 docEdit.ts;畫面在 CabinetView 的 CabinetDocDetail、DocConflictView)。
// 開始編輯時向伺服器讀一次文件,內文與版本是同一次回應;之後清單定時重讀,不影響這份基準。
// 存檔只送改過的欄位;改了內文就帶基準版本,伺服器發現別人改過回 409,不寫入(IssueRemote.saveDocEdit)。

/// 編輯中的一份文件
struct DocEdit {
    /// 這一次編輯:等回應時使用者取消或改編輯別份,回來的結果不能套到新的上面
    let session = UUID()
    /// 開始編輯時讀到的內容與版本
    let base: RemoteDoc
    var title: String
    var body: String
    /// 版本衝突時目前最新的文件
    var conflict: RemoteDoc?
    var error: String?
    var busy = false

    init(_ base: RemoteDoc) {
        self.base = base
        title = base.doc.title
        body = base.doc.body
    }

    var docId: String { base.doc.id }
    var hasTitle: Bool { !title.trimmingCharacters(in: .whitespaces).isEmpty }
}

extension Cabinet {
    /// 開始編輯:向伺服器讀一次目前的內容與版本
    static func loadEditBase(_ app: AppState, _ id: String) async throws -> RemoteDoc {
        let org = app.currentOrgId
        return try await remote.run { try $0.getDoc(org: org, id: id) }
    }

    /// 存編輯內容。成功(或沒改)回 nil;版本衝突回目前最新的文件(沒有寫入),其他錯誤照丟
    static func saveEdit(_ app: AppState, base: RemoteDoc, title: String, body: String, overwrite: String? = nil) async throws -> RemoteDoc? {
        let org = app.currentOrgId
        let result = try await remote.run { try $0.saveDocEdit(org: org, base: base, title: title, body: body, overwrite: overwrite) }
        switch result {
        case .conflict(let latest):
            return latest
        case .saved(let saved):
            if let saved, app.currentOrgId == org { applySaved(app, saved) }
            return nil
        }
    }
}

/// 文件櫃畫面的編輯狀態。任何失敗都留著打的內容;只有存檔成功、按取消、使用者自己切到別處才放掉
@MainActor
final class CabinetDocEditor: ObservableObject {
    @Published var edit: DocEdit?
    /// 正在讀取、等著開始編輯的文件 id
    @Published private(set) var opening: String?

    var isSaving: Bool { edit?.busy == true }

    func begin(_ app: AppState, _ id: String) async throws {
        guard opening != id else { return }
        opening = id
        do {
            let base = try await Cabinet.loadEditBase(app, id)
            guard opening == id else { return }   // 等回應時使用者切到別處了
            opening = nil
            edit = DocEdit(base)
        } catch {
            guard opening == id else { return }
            opening = nil
            throw error
        }
    }

    /// overwrite = 衝突後使用者確認要覆蓋的版本
    func save(_ app: AppState, overwrite: String? = nil) async {
        guard let e = edit, !e.busy, e.hasTitle else { return }
        if let message = DocTemplates.validate(e.body, in: Cabinet.templateDocs(app)) {
            edit?.error = message
            return
        }
        edit?.busy = true
        edit?.error = nil
        do {
            let conflict = try await Cabinet.saveEdit(app, base: e.base, title: e.title, body: e.body, overwrite: overwrite)
            guard edit?.session == e.session else { return }
            if let conflict {
                edit?.conflict = conflict
                edit?.busy = false
            } else {
                edit = nil
            }
        } catch {
            guard edit?.session == e.session else { return }
            edit?.error = error.localizedDescription
            edit?.busy = false
        }
    }

    /// 使用者取消,或自己切到別的地方;keeping = 切到的那份就是編輯中的,不放掉
    func leave(keeping id: String? = nil) {
        if opening != id { opening = nil }
        if edit?.docId != id { edit = nil }
    }

    /// 右側要顯示哪一份文件。清單裡沒有編輯中的那份了(被刪除、搬走、看不到了)還是顯示它(gone),編輯器不能卸載
    static func detailDoc(_ docs: [CabinetDoc], selected: String?, editing: DocEdit?) -> (doc: CabinetDoc, gone: Bool)? {
        let id = editing?.docId ?? selected
        if let doc = docs.first(where: { $0.id == id }) { return (doc, false) }
        return editing.map { ($0.base.doc, true) }
    }
}

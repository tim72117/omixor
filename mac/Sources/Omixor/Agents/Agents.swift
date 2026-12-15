import CryptoKit
import Foundation
import SwiftUI

// 虛擬角色:每個角色有職責說明(給 AI 的角色設定)、例行任務與被指派的單次任務。
// omixor 不自己跑 AI:任務排在這裡,由 Claude Code 透過 MCP 以角色身分領取(agent_task_claim)、做完回報(agent_task_report)。
// 例行任務到時間時,omixor 會替該角色排一筆任務等人叫 AI 來領。
// 角色與任務存在 core(目前連線的 core server:遠端 omixor 或本機模式的本機守護服務),透過 /agents 與 /agent-tasks 讀寫
// (AgentRemote.swift),例行任務由伺服器排,領取時伺服器發角色憑證。組織資料夾裡舊的 agents.json 只在第一次匯入本機服務時讀(LocalCore.swift)。
// 沒有內建預設角色,也不從其他檔案匯入:新組織一開始沒有任何角色,由使用者自己建立。

struct Agent: Codable, Hashable, Identifiable {
    var id: String
    var name: String
    var role = ""                 // 一句話職稱
    var symbol = "person.crop.circle"
    var color = "blue"            // AgentPalette 的名稱
    var instructions = ""         // 給 AI 的角色設定(Markdown)
    var active = true
    var routines: [AgentRoutine] = []
    var createdAt = Date.now
    /// 文件櫃存取範圍:key 是區塊 id(例如 levels)或頁籤網址(例如 /studio/tools);頁籤的設定優先於區塊
    var docAccess: [String: DocAccess] = [:]

    /// 這個角色對某個位置的權限(nil = 不能存取)
    /// project:專案 id(空 = 未分專案)。專案的 key 是 "<專案 id>:<區塊 id 或頁籤網址>"(同 core 的 DocAccessKey / AccessIn)
    func access(section: String, tab: String?, project: String = "") -> DocAccess? {
        let key = { (k: String) in project.isEmpty ? k : "\(project):\(k)" }
        if let tab, let a = docAccess[key(tab)] { return a == .none ? nil : a }
        guard let a = docAccess[key(section)], a != .none else { return nil }
        return a
    }

    func canRead(section: String, tab: String?) -> Bool { access(section: section, tab: tab) != nil }
    func canWrite(section: String, tab: String?) -> Bool { access(section: section, tab: tab) == .write }
}

enum DocAccess: String, Codable, CaseIterable, Identifiable {
    case none, read, write
    var id: String { rawValue }
    var label: String { self == .none ? "不能存取" : self == .read ? "可讀" : "可讀寫" }
}

extension Agent {
    // 手寫解碼:舊的 agents.json 沒有新欄位時用預設值,不會整份讀不出來
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        // 寬鬆解碼(LossyDecoding.swift):routines 是 null 或某一筆壞掉、docAccess 有不認得的權限,都不影響其他欄位
        id = try c.decode(String.self, forKey: .id)
        name = c.lossy(.name, default: id)
        role = c.lossy(.role, default: "")
        symbol = c.lossy(.symbol, default: "person.crop.circle")
        color = c.lossy(.color, default: "blue")
        instructions = c.lossy(.instructions, default: "")
        active = c.lossy(.active, default: true)
        routines = c.lossyArray(AgentRoutine.self, .routines)
        createdAt = c.lossy(.createdAt, default: .now)
        docAccess = c.lossyDictionary(DocAccess.self, .docAccess)
    }
}

enum AgentPalette {
    static let names = ["blue", "teal", "green", "orange", "pink", "purple", "indigo", "gray"]
    static func color(_ name: String) -> Color {
        switch name {
        case "teal": return .teal
        case "green": return .green
        case "orange": return .orange
        case "pink": return .pink
        case "purple": return .purple
        case "indigo": return .indigo
        case "gray": return .gray
        default: return .blue
        }
    }
}

enum RoutineKind: String, Codable, CaseIterable, Identifiable {
    case daily, weekly, hourly
    var id: String { rawValue }
    var label: String { self == .daily ? "每天" : self == .weekly ? "每週" : "每隔幾小時" }
}

/// 例行任務:到時間就替角色排一筆任務
struct AgentRoutine: Codable, Hashable, Identifiable {
    var id = UUID().uuidString
    var title: String
    var instructions = ""
    var kind: RoutineKind = .daily
    var hour = 9
    var minute = 0
    var weekday = 2               // 1 = 週日 … 7 = 週六(Calendar 的定義)
    var everyHours = 6
    var priority: IssuePriority = .normal
    var enabled = true
    var createdAt = Date.now
    var lastRunAt: Date?

    static let weekdayNames = ["日", "一", "二", "三", "四", "五", "六"]

    var scheduleLabel: String {
        let t = String(format: "%02d:%02d", hour, minute)
        switch kind {
        case .daily: return "每天 \(t)"
        case .weekly: return "每週\(Self.weekdayNames[(max(1, min(7, weekday)) - 1)] ) \(t)"
        case .hourly: return "每 \(everyHours) 小時"
        }
    }

    /// 上次排程(沒有就從建立時間)之後的下一個時間點
    func nextRun(calendar: Calendar = .current) -> Date {
        let base = lastRunAt ?? createdAt
        switch kind {
        case .hourly:
            return base.addingTimeInterval(TimeInterval(max(1, everyHours) * 3600))
        case .daily:
            return calendar.nextDate(after: base, matching: DateComponents(hour: hour, minute: minute), matchingPolicy: .nextTime) ?? base
        case .weekly:
            return calendar.nextDate(after: base, matching: DateComponents(hour: hour, minute: minute, weekday: weekday),
                                     matchingPolicy: .nextTime) ?? base
        }
    }
}

extension AgentRoutine {
    // 寬鬆解碼(LossyDecoding.swift):不認得的 kind → daily、priority → normal;缺的欄位用預設值。id 必填(缺了略過這一筆)
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = c.lossy(.title, default: "")
        instructions = c.lossy(.instructions, default: "")
        kind = c.lossyEnum(.kind, default: .daily)
        hour = c.lossy(.hour, default: 9)
        minute = c.lossy(.minute, default: 0)
        weekday = c.lossy(.weekday, default: 2)
        everyHours = c.lossy(.everyHours, default: 6)
        priority = c.lossyEnum(.priority, default: .normal)
        enabled = c.lossy(.enabled, default: true)
        createdAt = c.lossy(.createdAt, default: .distantPast)
        lastRunAt = c.lossyOptional(Date.self, .lastRunAt)
    }
}

enum AgentTaskStatus: String, Codable, CaseIterable, Identifiable {
    case queued, inProgress, blocked, done, canceled
    var id: String { rawValue }
    var label: String {
        switch self {
        case .queued: return "待領取"
        case .inProgress: return "進行中"
        case .blocked: return "需要協助"
        case .done: return "完成"
        case .canceled: return "已取消"
        }
    }
    var color: Color {
        switch self {
        case .queued: return .secondary
        case .inProgress: return .blue
        case .blocked: return .orange
        case .done: return .green
        case .canceled: return .gray
        }
    }
    var icon: String {
        switch self {
        case .queued: return "tray"
        case .inProgress: return "arrow.triangle.2.circlepath"
        case .blocked: return "hand.raised"
        case .done: return "checkmark.circle"
        case .canceled: return "xmark.circle"
        }
    }
    var isOpen: Bool { self == .queued || self == .inProgress || self == .blocked }
}

struct AgentTaskNote: Codable, Hashable, Identifiable {
    var id = UUID()
    var author: String            // person id、"mcp" 或角色 id(以 agent: 開頭);伺服器的是名稱或 email
    var text: String
    var at = Date.now
}

extension AgentTaskNote {
    init(from decoder: Decoder) throws {
        // 伺服器(core)的留言 id 不一定是 UUID:換成由內容算出的固定 UUID(不會送回伺服器)
        let c = try decoder.container(keyedBy: CodingKeys.self)
        author = c.lossy(.author, default: "")
        text = c.lossy(.text, default: "")
        at = c.lossy(.at, default: .distantPast)
        let raw = c.lossyOptional(String.self, .id)
        id = raw.flatMap(UUID.init(uuidString:)) ?? AgentTaskNote.stableId(raw ?? "\(author)|\(at.timeIntervalSince1970)|\(text)")
    }

    static func stableId(_ s: String) -> UUID {
        var b = Array(SHA256.hash(data: Data(s.utf8)).prefix(16))
        b[6] = b[6] & 0x0f | 0x50
        b[8] = b[8] & 0x3f | 0x80
        return UUID(uuid: (b[0], b[1], b[2], b[3], b[4], b[5], b[6], b[7], b[8], b[9], b[10], b[11], b[12], b[13], b[14], b[15]))
    }
}

struct AgentTask: Codable, Hashable, Identifiable {
    var id: String                // T-1
    var title: String
    var instructions = ""         // Markdown
    var agentId: String
    var status: AgentTaskStatus = .queued
    var priority: IssuePriority = .normal
    var createdBy: String         // person id、"mcp" 或 "routine"
    var routineId: String?
    var createdAt = Date.now
    var updatedAt = Date.now
    var claimedAt: Date?
    var completedAt: Date?
    var result = ""               // 完成時的回報(Markdown)
    var links: [String] = []      // 相關的 Issue id 或網址
    var notes: [AgentTaskNote] = []
    /// 領取租約的到期時間(遠端模式、進行中才有);鎖定期間別人不能領
    var lockedUntil: Date?
    /// 領取者(email 或名稱,遠端模式才有,只供顯示)
    var claimedBy: String?

    var number: Int { Int(id.filter(\.isNumber)) ?? 0 }
    /// 相關的 Issue key(links 裡第一個長得像 Issue key 的:ISS-<n> 或 <專案代號>-<n>,規則見 Issue.looksLikeKey)。
    /// 只看格式;手上有 Issue 清單時用 issueKey(in:),內部 id 與舊 key 也認得,且回傳目前的 key
    var issueId: String? { links.first(where: Issue.looksLikeKey) }
    /// 相關的 Issue 的目前 key:links 裡第一個對得到清單中 Issue 的(內部 id 或 key);都對不到退回 issueId
    func issueKey(in issues: [Issue]) -> String? {
        for l in links { if let i = issues.first(where: { $0.matches(l) }) { return i.id } }
        return issueId
    }
}

extension String {
    /// 摺起時顯示的開頭:最多 lines 行、chars 字(沒有超過就原樣回傳)
    func excerpt(lines: Int = 6, chars: Int = 400) -> String {
        let out = split(separator: "\n", omittingEmptySubsequences: false).prefix(lines).joined(separator: "\n")
        return out.count > chars ? String(out.prefix(chars)) : out
    }
}

extension AgentTask {
    // 手寫解碼:伺服器(core)沒有 routineId、links/notes 可能是 null、未知的狀態或優先度不要讓整份讀不出來
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = c.lossy(.title, default: "")
        instructions = c.lossy(.instructions, default: "")
        agentId = c.lossy(.agentId, default: "")
        status = c.lossyEnum(.status, default: .queued)
        priority = c.lossyEnum(.priority, default: .normal)
        createdBy = c.lossy(.createdBy, default: "")
        routineId = c.lossyOptional(String.self, .routineId)
        createdAt = c.lossy(.createdAt, default: .distantPast)
        updatedAt = c.lossy(.updatedAt, default: createdAt)
        claimedAt = c.lossyOptional(Date.self, .claimedAt)
        completedAt = c.lossyOptional(Date.self, .completedAt)
        result = c.lossy(.result, default: "")
        links = c.lossyArray(String.self, .links)
        notes = c.lossyArray(AgentTaskNote.self, .notes)
        lockedUntil = c.lossyOptional(Date.self, .lockedUntil)
        claimedBy = c.lossyOptional(String.self, .claimedBy)
    }

    /// 需要人處理:角色回報了 blocked(側邊欄徽章、需要協助頁、派發頁的原因都用這個條件)
    var needsHelp: Bool { status == .blocked }

    /// 角色的問題:回報 blocked 時寫的結果(通常最完整);沒有就用最後一則過程記錄
    var blockQuestion: String {
        if !result.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return result }
        return notes.last?.text ?? ""
    }

    /// 租約文字(進行中且有鎖定時間才有),例如「鎖定到 11:50」
    var leaseLabel: String? {
        guard status == .inProgress, let u = lockedUntil else { return nil }
        let who = claimedBy.flatMap { $0.isEmpty ? nil : $0 }
        return (who.map { "\($0) · " } ?? "") + "鎖定到 " + u.formatted(date: .omitted, time: .shortened)
    }
}

/// 領取時伺服器發的角色憑證(綁單一任務;secret 只在領取時給一次,不要存檔)
struct AgentCredential: Hashable {
    var agentId: String
    var taskId: String
    var secret: String
    var expiresAt: String
    /// 角色端點(<server>/mcp/agent),用 Authorization: Bearer <agentId>:<secret> 連
    var endpoint: String
    /// 這次領取的驗證碼:執行者用它以角色身分回報(worker/report);舊 server 沒給就是空字串
    var code = ""
}

/// 領取結果:沒有可領的任務時 task 是 nil;本機模式沒有 credential
struct AgentClaim {
    var agent: Agent?
    var task: AgentTask?
    var credential: AgentCredential?
    /// server 會自己把完成任務的結果貼到連到的 Issue(舊 server 沒有這個欄位,不會貼)
    var autoPostsResult = false
}

struct AgentData: Codable {
    var agents: [Agent] = []
    var tasks: [AgentTask] = []
}

/// 一次自動執行固定用的組織與連線:挑到任務時決定,之後的領取、續約、回報、查狀態都用它。
/// 執行中切換組織(或連線)也不會打到另一個組織的同號任務
struct AgentRunTarget {
    let org: String
    let remote: IssueRemote
}

@MainActor
final class AgentStore {
    let app: AppState
    private var timer: Timer?
    init(app: AppState) { self.app = app }

    static let routineAuthor = "routine"

    // MARK: - core server
    // 角色與任務一律透過 core server(IssueServerConfig.current:遠端 omixor 或本機守護服務);例行任務由 server 排(core 的 StartRoutines)。

    private var remoteClient: IssueRemote?
    /// 目前連的 core server 的用戶端(和 Issue 同一個;連線換了會換新的)
    var remote: IssueRemote {
        let cfg = IssueServerConfig.current
        if let c = remoteClient, c.matches(cfg) { return c }   // 連線設定與組織的 token 範圍都相同才沿用
        let c = IssueRemote(config: cfg)
        remoteClient = c
        return c
    }
    /// 最近一次和伺服器溝通的錯誤(nil = 正常)
    private(set) var remoteError: String?
    private var poller: Timer?
    /// 多久重新讀一次(秒);0 = 不定時讀
    static var pollInterval: TimeInterval = NSClassFromString("XCTestCase") != nil ? 0 : 10

    private func remoteFailed(_ e: Error) {
        let msg = e.localizedDescription
        if remoteError != msg { NSLog("虛擬角色(omixor server):%@", msg) }
        remoteError = msg
    }

    private func startPolling() {
        guard poller == nil, Self.pollInterval > 0 else { return }
        poller = Timer.scheduledTimer(withTimeInterval: Self.pollInterval, repeats: true) { [weak self] _ in
            Task { @MainActor in await self?.poll() }
        }
    }

    private var polling = false
    /// 定時重讀:請求在背景跑,上一輪還沒回來就跳過這一輪
    private func poll() async {
        guard !polling else { return }
        polling = true
        defer { polling = false }
        await reload()
    }

    /// 在背景讀目前組織的角色、任務與組織鏈,回主執行緒才更新畫面(定時重讀、切換組織用;不擋主執行緒)
    @discardableResult
    func reload() async -> Bool {
        let org = app.currentOrgId, r = remote
        let before = (app.agents, app.agentTasks)
        do {
            let (agents, tasks, chain) = try await r.run { r -> ([Agent], [AgentTask], Result<OrgChain, Error>) in
                let agents = try r.listAgents(org: org)
                let tasks = try r.listTasks(org: org).sorted { $0.number > $1.number }
                // 組織鏈另外讀;讀不到不影響角色與任務
                let chain = Result { try r.getChain(org: org) }
                return (agents, tasks, chain)
            }
            guard app.currentOrgId == org else { return false }
            remoteError = nil
            // 讀的期間畫面上的資料被寫入改過:這次讀到的可能比較舊,等下一輪
            if app.agents == before.0, app.agentTasks == before.1 {
                if agents != app.agents { app.agents = agents }
                if tasks != app.agentTasks { app.agentTasks = tasks }
            }
            switch chain {
            case .success(let c):
                app.orgChainError = nil
                if c != app.orgChain { app.orgChain = c }
            case .failure(let e):
                app.orgChainError = e.localizedDescription
            }
            return true
        } catch {
            if app.currentOrgId == org { remoteFailed(error) }
            return false
        }
    }

    /// 換組織:先清掉(讀不到也不會顯示別的組織的角色),之後由 reload() 在背景讀
    func clearForOrgChange() {
        app.agents = []
        app.agentTasks = []
        app.orgChain = OrgChain()
        startPolling()
    }

    /// 重新讀目前組織的角色與任務(內容有變才更新畫面)
    @discardableResult
    func refresh() -> Bool {
        do {
            let org = app.currentOrgId
            let agents = try remote.listAgents(org: org)
            let tasks = try remote.listTasks(org: org).sorted { $0.number > $1.number }
            remoteError = nil
            if agents != app.agents { app.agents = agents }
            if tasks != app.agentTasks { app.agentTasks = tasks }
            loadChain()   // 組織鏈另外讀;讀不到不影響角色與任務
            return true
        } catch {
            remoteFailed(error)
            return false
        }
    }

    /// 目前的組織與連線(自動執行挑任務時固定下來)
    var runTarget: AgentRunTarget { AgentRunTarget(org: app.currentOrgId, remote: remote) }

    /// 畫面上顯示的還是不是這個組織與連線(是才更新清單、記活動紀錄)
    func isShowing(_ t: AgentRunTarget) -> Bool { app.currentOrgId == t.org && t.remote.config == IssueServerConfig.current }

    /// 那個組織裡這筆任務目前的狀態(角色可能自己回報過);讀不到回 nil
    func latestTask(_ id: String, in target: AgentRunTarget) -> AgentTask? {
        if isShowing(target) {
            refresh()
            return task(id)
        }
        return (try? target.remote.listTasks(org: target.org))?.first { $0.id == id }
    }

    /// 把伺服器回傳的任務放進清單(新的放最前面)
    func merge(_ t: AgentTask) {
        if let i = app.agentTasks.firstIndex(where: { $0.id == t.id }) { app.agentTasks[i] = t } else { app.agentTasks.insert(t, at: 0) }
    }

    func load() {
        // 換組織或剛連上:先清掉,讀不到也不會顯示別的組織的角色
        app.agents = []
        app.agentTasks = []
        app.orgChain = OrgChain()
        refresh()
        startPolling()
    }

    /// 開始定時重讀(例行任務由 server 排,App 不再自己排)
    func start(timer enabled: Bool = true) {
        guard enabled else { return }
        startPolling()
    }

    // MARK: - 查詢

    func agent(_ id: String) -> Agent? {
        app.agents.first { $0.id.caseInsensitiveCompare(id) == .orderedSame }
            ?? app.agents.first { $0.name == id }
    }

    func task(_ id: String) -> AgentTask? {
        app.agentTasks.first { $0.id.caseInsensitiveCompare(id) == .orderedSame }
    }

    func tasks(for agentId: String) -> [AgentTask] { app.agentTasks.filter { $0.agentId == agentId } }

    func authorName(_ author: String) -> String {
        if author == Self.routineAuthor { return "例行排程" }
        if author == ChainNode.author { return "組織鏈" }
        if author.hasPrefix("agent:") { return agent(String(author.dropFirst(6)))?.name ?? author }
        return app.name(of: author == IssueStore.mcpAuthor ? .mcp : .person(author))
    }

    // MARK: - 角色

    func upsert(_ a: Agent) {
        do { try save(agent: a) } catch { remoteFailed(error) }
    }

    /// 新增或修改角色(送到伺服器,要組織管理員),回傳伺服器存下來的內容
    @discardableResult
    func save(agent a: Agent) throws -> Agent {
        let saved = try remote.saveAgent(org: app.currentOrgId, a)
        remoteError = nil
        if let i = app.agents.firstIndex(where: { $0.id == saved.id }) { app.agents[i] = saved } else { app.agents.append(saved) }
        return saved
    }

    /// 刪除角色:未完成的任務一併取消(伺服器處理,也會把它從組織鏈與頻道拿掉)
    func delete(_ id: String) {
        do {
            try remote.deleteAgent(org: app.currentOrgId, id: id)
            remoteError = nil
            app.agents.removeAll { $0.id == id }
            refresh()
        } catch { remoteFailed(error) }
    }

    func newId(for name: String) -> String {
        let ascii = name.lowercased().unicodeScalars.map { CharacterSet.alphanumerics.contains($0) && $0.isASCII ? String($0) : "-" }.joined()
        let base = ascii.split(separator: "-").joined(separator: "-")
        let root = base.isEmpty ? "agent-\(app.agents.count + 1)" : base
        var id = root
        var n = 2
        while app.agents.contains(where: { $0.id == id }) { id = "\(root)-\(n)"; n += 1 }
        return id
    }

    // MARK: - 任務

    @discardableResult
    func assign(to agentId: String, title: String, instructions: String = "", priority: IssuePriority = .normal,
                links: [String] = [], by author: String, routineId: String? = nil) -> AgentTask? {
        guard let agent = agent(agentId) else { return nil }
        do {
            let t = try remote.assignTask(org: app.currentOrgId, agent: agent.id, title: title, instructions: instructions,
                                          priority: priority, links: links, author: author)
            remoteError = nil
            merge(t)
            app.log(IssueStore(app: app).actor(author), "person.badge.clock", "指派 \(t.id)「\(title)」給\(agent.name)", .automation)
            return t
        } catch {
            remoteFailed(error)
            return nil
        }
    }

    /// 不能直接改任務:狀態變更走 cancel、requeue、claim、report(伺服器決定時間與憑證)
    @discardableResult
    func update(_ id: String, _ change: (inout AgentTask) -> Void) -> AgentTask? {
        remoteError = "不能直接改任務,請用取消、退回待領取、領取或回報"
        return nil
    }

    /// 在任務留備註(用回報的 note,狀態不變)
    func note(_ id: String, _ text: String, by author: String) -> AgentTask? {
        let s = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return task(id) }
        return try? report(id, status: nil, result: nil, note: s, links: nil)
    }

    /// 取消任務(要組織管理員)
    @discardableResult
    func cancel(_ id: String) -> AgentTask? {
        do {
            let t = try remote.cancelTask(org: app.currentOrgId, id: id)
            remoteError = nil
            merge(t)
            return t
        } catch { remoteFailed(error); return nil }
    }

    /// 退回待領取 / 重新排入(要組織管理員;領取的憑證會失效)
    @discardableResult
    func requeue(_ id: String) -> AgentTask? {
        do {
            let t = try remote.requeueTask(org: app.currentOrgId, id: id)
            remoteError = nil
            merge(t)
            return t
        } catch { remoteFailed(error); return nil }
    }

    /// 同 cancel,但請求在背景跑(畫面按鈕用;不擋主執行緒)
    func cancelAsync(_ id: String) async -> AgentTask? {
        let org = app.currentOrgId, r = remote
        do {
            let t = try await r.run { try $0.cancelTask(org: org, id: id) }
            remoteError = nil
            if app.currentOrgId == org { merge(t) }
            return t
        } catch { remoteFailed(error); return nil }
    }

    /// 人回覆需要協助的任務:回覆記成以本人署名的備註、任務退回待領取(要組織管理員);請求在背景跑(畫面按鈕用;不擋主執行緒)
    func replyAsync(_ id: String, text: String) async throws -> AgentTask? {
        let org = app.currentOrgId, r = remote
        do {
            let t = try await r.run { try $0.replyTask(org: org, id: id, text: text) }
            remoteError = nil
            if app.currentOrgId == org { merge(t) }
            return t
        } catch {
            remoteFailed(error)
            throw MCPToolError(error.localizedDescription)
        }
    }

    /// 角色領取任務:給 id 就領那筆,否則領最優先、最早的一筆待領取任務
    func claim(agent agentId: String, task id: String? = nil) throws -> AgentTask? {
        try claimWithCredential(agent: agentId, task: id).task
    }

    /// 同 claim;伺服器另外發一組綁這筆任務的角色憑證(secret 只有這一次,不存檔)。target 不給 = 目前的組織
    func claimWithCredential(agent agentId: String, task id: String? = nil, in target: AgentRunTarget? = nil) throws -> AgentClaim {
        let target = target ?? runTarget
        let name = isShowing(target) ? agent(agentId)?.id ?? agentId : agentId
        do {
            let c = try target.remote.claimTask(org: target.org, agent: name, task: id)
            guard isShowing(target) else { return c }
            remoteError = nil
            if let t = c.task {
                merge(t)
                let a = c.agent ?? agent(t.agentId)
                app.log(.ai(t.agentId), "figure.walk", "\(a?.name ?? t.agentId)開始處理 \(t.id)「\(t.title)」", .automation)
            }
            return c
        } catch {
            remoteFailed(error)
            throw MCPToolError(error.localizedDescription)
        }
    }

    /// workerCode 非空:以角色身分回報(領取者用領取驗證碼);空字串是一般回報(署名是登入的人)
    func report(_ id: String, status: AgentTaskStatus?, result: String?, note: String?, links: [String]?, workerCode: String = "",
                in target: AgentRunTarget? = nil) throws -> AgentTask? {
        let target = target ?? runTarget
        do {
            let before = task(id)
            let t = try target.remote.reportTask(org: target.org, id: id, status: status, result: result, note: note, links: links, workerCode: workerCode)
            guard isShowing(target) else { return t }   // 已經切到別的組織:不動現在的清單與活動紀錄
            remoteError = nil
            merge(t)
            if let status, status != before?.status, let a = agent(t.agentId) {
                switch status {
                case .done: app.log(.ai(a.id), "checkmark.circle", "\(a.name)完成 \(t.id)「\(t.title)」", .automation)
                case .blocked: app.log(.ai(a.id), "hand.raised", "\(a.name)在 \(t.id)「\(t.title)」需要協助", .automation)
                default: break
                }
            }
            // 伺服器可能依組織鏈替建立者排了「檢視回報」任務:重讀一次
            if let status, status == .done || status == .blocked, status != before?.status { refresh() }
            return t
        } catch {
            remoteFailed(error)
            throw MCPToolError(error.localizedDescription)
        }
    }

    // MARK: - 例行任務

    /// 手動立刻排一筆例行任務
    func runNow(agent agentId: String, routine routineId: String) {
        do {
            merge(try remote.runRoutine(org: app.currentOrgId, agent: agentId, routine: routineId, author: app.me))
            remoteError = nil
        } catch { remoteFailed(error) }
    }

    /// 給 Claude Code 的一段話:貼到對話裡就會以角色身分領任務
    func prompt(agent: Agent, task: AgentTask? = nil) -> String {
        if let task {
            return "請以 omixor 的虛擬角色「\(agent.name)」(id: \(agent.id))處理任務 \(task.id):用 agent_task_claim 領取,照角色設定與任務說明完成,過程用 agent_task_report 回報,做完把結果回報成 done;要以該角色身分寫 Issue、留言或文件,必須改用 agent_task_claim 回傳的角色憑證連角色端點(/mcp/agent);一般 omixor 連線不能帶 agent 參數指定角色署名。"
        }
        return "請以 omixor 的虛擬角色「\(agent.name)」(id: \(agent.id))工作:用 agent_task_claim 依序領取它的待領取任務,照角色設定與任務說明完成並用 agent_task_report 回報,直到沒有任務為止;要以該角色身分寫 Issue、留言或文件,必須改用 agent_task_claim 回傳的角色憑證連角色端點(/mcp/agent);一般 omixor 連線不能帶 agent 參數指定角色署名。"
    }
}

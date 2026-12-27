import Foundation
import Observation

/// The Quarantine list: what Preen held back, and putting one item back. An item goes back only after a
/// dry run of the same item has opened a question and the person said yes. Only the id is sent, never a path.
@MainActor
@Observable
public final class QuarantineModel {
    public struct Question: Equatable, Sendable {
        public var entry: ProtectQuarantineEntry
        public var title: String
        public var body: String
        /// Set when the item cannot be put back: the reason in plain words. There is no yes then.
        public var whyNot: String?
        public var canPutBack: Bool { whyNot == nil }
    }

    public private(set) var entries: [ProtectQuarantineEntry] = []
    public private(set) var isLoading = false
    /// How many entries the lists left out.
    public private(set) var more = 0
    /// Counts the reads, so that only the newest one is taken.
    @ObservationIgnored private var reads = 0
    /// The person's list could not be read.
    public private(set) var failure: String?
    /// The helper's list could not be read.
    public private(set) var rootNotice: String?
    public private(set) var question: Question?
    /// The id being put back (or checked) now.
    public private(set) var working: String?
    /// Entry id to a result line. Kept after the entry leaves the list.
    public private(set) var outcomes: [String: String] = [:]
    /// The owner check's refusal line.
    public private(set) var notice: String?
    /// The titles of the sessions that held files came from, when known.
    private var sessions: [AgentQuarantineOrigin: String] = [:]

    public internal(set) var helperReady = false
    @ObservationIgnored public var ownerCheck: any OwnerCheck = NoOwnerCheck()

    @ObservationIgnored private let app: AppModel
    @ObservationIgnored private let client: any EngineService

    public init(app: AppModel, client: any EngineService) { self.app = app; self.client = client }

    // MARK: The list

    public func load() async {
        guard app.hasProtect else { return }
        reads += 1
        let read = reads
        isLoading = true
        defer { if read == reads { isLoading = false } }
        var all: [ProtectQuarantineEntry] = []
        var left = 0
        let own = await list(root: false)
        guard read == reads else { return }
        switch own {
        case .success(let list, let more):
            failure = nil
            left += more
            Self.merge(list, root: false, into: &all)
        case .failure(let why):
            failure = QuarantineText.listFailed(why)
        }
        if helperReady && app.capabilities.contains(protectRootCapability) {
            let system = await list(root: true)
            guard read == reads else { return }
            switch system {
            case .success(let list, let more):
                rootNotice = nil
                left += more
                Self.merge(list, root: true, into: &all)
            case .failure:
                rootNotice = QuarantineText.rootUnread
            }
        } else {
            rootNotice = nil
        }
        entries = all
        more = left
        await readTitles()
    }

    /// The most sessions asked for their title in one reading.
    private static let titlesAsked = 20

    private func readTitles() async {
        guard app.agentLog != nil else { return }
        let new = Set(entries.compactMap(\.origin)).filter { sessions[$0] == nil }
        for origin in new.prefix(Self.titlesAsked) {
            guard let info = try? await client.agentlogSession(agent: origin.agent, session: origin.session, span: nil)
            else { continue }
            let project = info.project.isEmpty ? "" : (info.project as NSString).lastPathComponent
            sessions[origin] = AgentLogText.line(info.title.isEmpty ? project : info.title, limit: 80)
        }
    }

    /// What Preen says of an entry: family, size and day, or for a file of a session where it came from.
    public func detail(_ e: ProtectQuarantineEntry) -> String {
        guard let origin = e.origin else { return QuarantineText.detail(e) }
        var plain = e
        plain.family = QuarantineText.from(origin.agent, title: sessions[origin] ?? "")
        return QuarantineText.detail(plain)
    }

    private static func merge(_ list: [ProtectQuarantineEntry], root: Bool, into all: inout [ProtectQuarantineEntry]) {
        var own = Set<String>()
        for var e in list where !e.id.isEmpty {
            // The first one of an id in this list wins. The reply's own root flag is not trusted.
            guard own.insert(e.id).inserted else { continue }
            e.root = root
            all.append(e)
        }
    }

    private enum Listed {
        case success([ProtectQuarantineEntry], more: Int)
        case failure(String)
    }

    private func list(root: Bool) async -> Listed {
        do {
            let call = try await client.protectQuarantine(root: root)
            for try await ev in call.events {
                switch ev {
                case .protectQuarantine(let e): return .success(e.entries, more: max(0, e.more))
                case .error(let e): return .failure(Self.message(e))
                default: break
                }
            }
            return .failure(EngineText.stopped)
        } catch {
            return .failure(Self.describe(error))
        }
    }

    // MARK: Putting back

    /// The Put back button: a dry run of this item, then the question.
    public func begin(_ e: ProtectQuarantineEntry) async {
        guard question == nil, working == nil else { return }
        guard entries.contains(where: { $0.id == e.id && $0.root == e.root }) else { return }
        working = e.id
        notice = nil
        defer { working = nil }
        let folder = QuarantineText.folder(e), family = e.origin == nil ? e.family : ""
        var q = Question(entry: e, title: QuarantineText.questionTitle(QuarantineText.name(e)),
                         body: QuarantineText.questionBody(folder: folder, family: family), whyNot: nil)
        switch await ask(e, dry: true) {
        case .answer(let r):
            // A dry run never sets done. It can go on when nothing stops it and something would come back.
            if !(r.reason == nil && r.left.isEmpty && !r.restored.isEmpty) { q.whyNot = QuarantineText.cannot(r.line, folder: folder) }
        case .busy:
            q.whyNot = QuarantineText.busy
        case .unclear(let line):
            q.whyNot = QuarantineText.cannot(line)
        }
        if q.whyNot != nil {
            q.title = QuarantineText.cannotTitle(QuarantineText.name(e))
            q.body = QuarantineText.cannotBody(folder: folder, family: family)
        }
        question = q
    }

    public func cancel() { question = nil; notice = nil }

    /// The person's yes. Only for the question that the same entry's dry run opened.
    public func confirm() async {
        guard let q = question, q.canPutBack, working == nil else { return }
        let e = q.entry
        working = e.id
        notice = nil
        if e.root {
            let checked = await ownerCheck.confirm(reason: OwnerText.restoreItem)
            // Cancel stays active while the check is open.
            guard question == q, helperReady else { working = nil; return }
            if let line = checked.line {
                working = nil
                notice = line
                return
            }
        }
        let name = QuarantineText.name(e)
        switch await ask(e, dry: false) {
        case .answer(let r):
            if r.done && r.left.isEmpty {
                outcomes[e.id] = QuarantineText.done(name)
            } else if r.done {
                outcomes[e.id] = QuarantineText.partly(name, left: r.left.count)
            } else {
                outcomes[e.id] = QuarantineText.failed(r.line)
            }
        case .busy:
            outcomes[e.id] = QuarantineText.busy
        case .unclear(let line):
            outcomes[e.id] = line.isEmpty ? QuarantineText.unconfirmed : QuarantineText.failed(line)
        }
        question = nil
        working = nil
        await load()
    }

    private enum Asked {
        case answer(ProtectRestoreDoneEvent)
        case busy
        case unclear(String)
    }

    private func ask(_ e: ProtectQuarantineEntry, dry: Bool) async -> Asked {
        do {
            let call = try await client.protectRestore(record: e.id, dryRun: dry, root: e.root)
            for try await ev in call.events {
                switch ev {
                case .protectRestoreDone(let r):
                    // An answer for another record, or for the other kind of request, is not the answer asked for.
                    guard r.record == e.id, r.dryRun == dry else { return .unclear("") }
                    return .answer(r)
                case .error(let err):
                    if err.code == "busy" { return .busy }
                    return .unclear(Self.message(err))
                default: break
                }
            }
            return .unclear("")
        } catch {
            // A real run that ended without an answer may have put the item back.
            return .unclear(dry ? Self.describe(error) : "")
        }
    }

    // MARK: Messages

    private static func message(_ e: ErrorEvent) -> String {
        e.message.isEmpty ? ProtectText.reason(e.code) : DisplayText.safe(e.message)
    }

    private static func describe(_ error: Error) -> String {
        if let e = error as? EngineError {
            if case .engine(_, let message) = e { return DisplayText.safe(message) }
        }
        return EngineText.stopped
    }
}

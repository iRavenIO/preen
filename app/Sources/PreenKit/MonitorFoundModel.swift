import Foundation
import Observation

/// One file real-time protection lists, as the view shows it. Only `path` is as the helper sent it; it is what
/// requests and comparisons use, never the screen.
public struct MonitorFoundItem: Equatable, Sendable, Identifiable {
    public let id: String
    public let path: String
    public let sha256: String
    public let name: String
    public let folder: String
    public let family: String
    public let found: Date?
    public let lastStopped: Date?
    public let count: UInt64
    public let held: Bool
    public let keptLasts: Bool
    public let group: String
    /// A held program that ran before its check ended: it was not stopped, and nothing may say so.
    public let started: Bool
    /// The held file left the path it was found at.
    public let moved: Bool
    /// `path` is where the file is: always for one that did not move, for a moved one only when the helper knows.
    /// Else `path` is the old place, which is never shown as the file's.
    public let located: Bool

    init(_ e: MonitorFoundEntry) {
        let here = e.moved == true ? e.movedTo : e.path
        id = e.id; path = here ?? e.path; sha256 = e.sha256
        located = here != nil
        name = DisplayText.safe((path as NSString).lastPathComponent)
        folder = here.map { DisplayText.safe(($0 as NSString).deletingLastPathComponent) } ?? ""
        family = DisplayText.safe(e.family)
        found = e.found > 0 ? Date(timeIntervalSince1970: TimeInterval(e.found)) : nil
        lastStopped = e.lastStopped > 0 ? Date(timeIntervalSince1970: TimeInterval(e.lastStopped)) : nil
        count = e.stopped; held = e.held; keptLasts = e.keptLasts
        group = e.group; started = e.started && e.held
        moved = e.moved == true
    }

    public var words: String { started ? MonitorText.startedBy : held ? MonitorText.stoppedBy : MonitorText.foundBy }
}

/// What became of a listed file that is not at its path any more.
public enum LostFile: Equatable, Sendable {
    /// Nothing is at the path: moved, deleted or given a new name, the engine does not say which.
    case gone
    /// The file at the path has another content than the listed one.
    case replaced
    /// The file at the path matches no rule, and its hash is not known.
    case noMatch
    /// The plan found it changed or gone.
    case changed

    /// Something is at the path that can be checked as a file of its own.
    public var hasFile: Bool { self == .replaced || self == .noMatch }
}

/// The files real-time protection found, the notices about them and the person's choice. A choice is planned by a
/// `ProtectionModel` of its own (`action`), so the confirmation and the report are those of a scan.
@MainActor
@Observable
public final class MonitorFoundModel {
    public static let every: Duration = .seconds(5)

    /// Held or unwanted files without a choice, newest first.
    public private(set) var items: [MonitorFoundItem] = []
    /// Files the person kept, newest first.
    public private(set) var kept: [MonitorFoundItem] = []
    /// Findings the helper holds and did not list.
    public private(set) var more: UInt64 = 0
    /// The line "Kept files" is open.
    public var showsKept = false
    /// The action on one file: its plan, confirmation and report. Nil when there is none.
    public private(set) var action: ProtectionModel?
    /// The item `action` is about.
    public private(set) var actionItem: MonitorFoundItem?
    /// The last file the person kept, while it can be undone.
    public private(set) var lastKept: MonitorFoundItem?
    /// Set when a kept file is kept only until the Mac restarts.
    public private(set) var keepNote: String?
    public private(set) var message: String?
    /// The listed file that was not at its path when the person acted on it. No action is offered for it.
    public private(set) var lost: (item: MonitorFoundItem, how: LostFile)?
    /// The sentence about the lost file, for its row. It means something only while `lost` is set.
    public private(set) var lostLine = ""
    public func isLost(_ item: MonitorFoundItem) -> Bool { lost?.item.id == item.id && lost?.item.sha256 == item.sha256 }
    /// The moved file the person was asked about taking off the list.
    public private(set) var forgetting: MonitorFoundItem?
    private var working = false

    /// Real-time protection is off: the list stays, and nothing holds its files.
    public var off: Bool {
        switch app.monitor?.state {
        case .off, .notBundled, .notInApplications: true
        default: false
        }
    }

    /// For the menu bar. Off, there is no mark: nothing is held.
    public var threatsHeld: Int { off ? 0 : items.filter(\.held).count }
    public var threatsStarted: Int { off ? 0 : items.filter(\.started).count }

    /// One action at a time: true from the request until the confirmation is answered and run.
    public var busy: Bool {
        if working { return true }
        switch action?.phase {
        case .scanning, .planning, .confirming, .running: return true
        default: return false
        }
    }

    @ObservationIgnored private let app: AppModel
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let poster: any AlertPoster
    @ObservationIgnored private let system: any SystemStateSource
    @ObservationIgnored private let ticker: any MemoryTicker
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let enabled: @MainActor () -> Bool
    @ObservationIgnored private let inFront: @MainActor () -> Bool
    @ObservationIgnored private var notices = MonitorFoundNotices()
    /// Every id the helper listed at the last reading, kept ones too.
    @ObservationIgnored private var listed: Set<String> = []
    @ObservationIgnored private var readSeq: UInt64?
    @ObservationIgnored private var lastLoad: Task<Void, Never>?
    @ObservationIgnored private var requests = 0
    @ObservationIgnored private var keptOnPersonList = false
    @ObservationIgnored private var loop: Task<Void, Never>?

    public init(app: AppModel, client: any EngineService, poster: any AlertPoster,
                system: any SystemStateSource = FixedSystemState(), ticker: any MemoryTicker = SystemTicker(),
                now: @escaping @Sendable () -> Date = { Date() },
                enabled: @escaping @MainActor () -> Bool = { true },
                inFront: @escaping @MainActor () -> Bool = { false }) {
        self.app = app; self.client = client; self.poster = poster; self.system = system
        self.ticker = ticker; self.now = now; self.enabled = enabled; self.inFront = inFront
    }

    /// The model of the real app, with its background look running.
    public static func started(app: AppModel, client: any EngineService, poster: any AlertPoster,
                               system: any SystemStateSource, enabled: @escaping @MainActor () -> Bool,
                               inFront: @escaping @MainActor () -> Bool) -> MonitorFoundModel {
        let m = MonitorFoundModel(app: app, client: client, poster: poster, system: system,
                                  enabled: enabled, inFront: inFront)
        m.start()
        return m
    }

    /// Starts the one loop. A second call does nothing.
    public func start() {
        guard loop == nil else { return }
        let ticker = self.ticker
        loop = Task { [weak self] in
            while !Task.isCancelled {
                await self?.look()
                do { try await ticker.sleep(Self.every) } catch { return }
            }
        }
    }

    public func stop() { loop?.cancel(); loop = nil }

    /// One look: the state, and the list when its count changed. Nothing while the Mac sleeps or is locked.
    func look() async {
        guard system.isAwake, let monitor = app.monitor else { return }
        let slow: Bool = switch monitor.state {
        case .off, .notBundled, .notInApplications, .afterRestart: true
        default: false
        }
        // A monitor that is off is looked at less often: nothing can be found by it.
        await monitor.refresh(ifOlderThan: slow ? .seconds(30) : Self.every)
        // The helper may have become ready only now, after the start of the app.
        await monitor.updateIfNeeded()
        if monitor.state == .needsHelper || (off && monitor.foundSeq == nil) {
            // Without the helper no choice works.
            items = []; kept = []; more = 0; listed = []; readSeq = nil; lastKept = nil
        } else if let seq = monitor.foundSeq {
            if seq != readSeq { await load() }
        } else {
            // A helper that comes back counts from the start again.
            readSeq = nil
        }
    }

    /// Reads the list again. Reads run one after another.
    public func load() async {
        let before = lastLoad
        let next = Task { [weak self] in
            await before?.value
            await self?.read()
        }
        lastLoad = next
        await next.value
    }

    private func nextID() -> String {
        requests += 1
        return "found-\(requests)"
    }

    private func read() async {
        guard let monitor = app.monitor, monitor.foundSeq != nil else { return }
        var id = nextID()
        guard case .success(var reply) = await monitor.client.send(MonitorWire.foundRequest(id: id, moved: true),
                                                                   timeout: .seconds(10)) else { return }
        if MonitorWire.refusesRequest(reply.reply, id: id) {
            id = nextID()
            guard case .success(let plain) = await monitor.client.send(MonitorWire.foundRequest(id: id),
                                                                       timeout: .seconds(10)) else { return }
            reply = plain
        }
        guard let found = MonitorWire.decodeFound(reply.reply, id: id) else { return }
        readSeq = found.seq
        listed = Set(found.entries.map(\.id))
        items = found.entries.filter { !$0.kept && ($0.held || $0.group == "unwanted") }
            .sorted { $0.found > $1.found }.map(MonitorFoundItem.init)
        kept = found.entries.filter(\.kept).sorted { $0.found > $1.found }.map(MonitorFoundItem.init)
        more = found.more
        guard !off else { return }
        for body in notices.take(items, enabled: enabled(), pageInFront: inFront()) {
            // An id of its own, so that a later notice does not take the place of an earlier one.
            await poster.post(PostedAlert(kind: .threatFound, title: MonitorText.noticeTitle, body: body,
                                          target: .protection, id: "monitor.\(UUID().uuidString)"))
        }
    }

    // MARK: Actions

    /// A new action may begin: no other one runs, and the Protection screen is not in the middle of its own.
    private func begin() -> Bool {
        guard !busy else { return false }
        message = nil; keepNote = nil; lost = nil
        switch app.protection?.active.phase {
        case .scanning, .planning, .confirming, .running: message = ProtectText.fileBusy; return false
        default: break
        }
        action = nil; actionItem = nil
        return true
    }

    private func newProtection() -> ProtectionModel {
        let p = ProtectionModel(app: app, client: client, now: now)
        p.helperReady = app.protection?.helperReady ?? false
        return p
    }

    public func quarantine(_ item: MonitorFoundItem) async { await act(item, delete: false) }
    public func delete(_ item: MonitorFoundItem) async { await act(item, delete: true) }

    private func act(_ item: MonitorFoundItem, delete: Bool) async {
        // Nothing is planned for a file that moved: it is kept or taken off the list.
        guard !item.moved else { return }
        guard begin() else { return }
        working = true
        defer { working = false }
        let p = newProtection()
        action = p; actionItem = item
        await p.act(onFile: item.path, finding: item.id, sha256: item.sha256, delete: delete)
        await settle(p)
    }

    /// A refusal becomes this model's message, and the list is read again.
    private func settle(_ p: ProtectionModel) async {
        if case .failed(let sentence) = p.phase {
            message = sentence
            if let item = actionItem, let how = p.lostFile { lost = (item, how); lostLine = sentence }
            action = nil; actionItem = nil
            await load()
            // The helper finds a held file by its device and number: it may know where this one went.
            if let was = lost, was.how == .gone,
               let now = items.first(where: { $0.id == was.item.id && $0.moved && $0.located }) {
                message = ProtectText.moved(was.item.name, to: now.name, in: now.folder, from: was.item.folder)
            }
        }
    }

    /// The person said yes to the confirmation of `action`. The owner check comes before anything runs.
    public func confirm() async {
        guard !working, let p = action, p.phase == .confirming else { return }
        let delete = p.plan?.deletePermanently == true
        if delete && !p.canConfirmDelete { return }
        working = true
        defer { working = false }
        message = nil
        if p.rootPlan != nil {
            // The helper's plan asks for itself, so the person is asked once.
            await p.confirmWithHelper()
            if p.phase == .confirming { message = p.ownerLine; return }
        } else {
            if let line = await app.ownerCheck.confirm(reason: MonitorText.actReason(delete: delete)).line {
                message = line
                return
            }
            guard action === p, p.phase == .confirming else { return }
            await p.confirm()
            // Refused at the run as needing the helper: its plan is confirmed again.
            if !p.helperIDs.isEmpty { await p.planFileWithHelper(delete: delete) }
        }
        await settle(p)
        await load()
    }

    /// The person went on to a scan or a check: the word about the lost file is said, and its row is as before.
    public func looked() {
        guard lost != nil else { return }
        lost = nil; message = nil
    }

    /// Closes the confirmation or the report.
    public func dismiss() {
        guard !working, action?.phase != .running else { return }
        action = nil; actionItem = nil
    }

    private func change(_ request: (String) -> HelperRequest) async -> MonitorWire.Change {
        guard let monitor = app.monitor else { return .failed }
        let id = nextID()
        guard case .success(let reply) = await monitor.client.send(request(id), timeout: .seconds(10)) else { return .failed }
        return MonitorWire.decodeChange(reply.reply, id: id)
    }

    /// `item` is the one the person was shown, never a newer reading of it.
    public func keep(_ item: MonitorFoundItem) async {
        // Keep names a place in the person's list: a file whose place is not known has none.
        guard item.located, begin() else { return }
        working = true
        defer { working = false }
        // Keep lets known harmful software start, so the person proves who they are first.
        if item.held || item.group == "malware", let line = await app.ownerCheck.confirm(reason: keepReason(item)).line {
            message = line
            return
        }
        switch await change({ MonitorWire.keepRequest(id: $0, finding: item.id, sha256: item.sha256, group: item.group) }) {
        case .done:
            // A moved file cannot be held again, so no undo is offered for it.
            if !item.moved { lastKept = item }
            if !item.keptLasts { keepNote = MonitorText.keptUntilRestart }
            // For a moved file the list may name only this file: its present path together with its hash.
            keptOnPersonList = item.moved && item.sha256.isEmpty ? false
                : await newProtection().keepOnly(file: item.path, sha256: item.sha256)
            if !keptOnPersonList { message = MonitorText.keptOnlyHere }
        case .unknownFinding: message = MonitorText.notListed
        case .changed: message = MonitorText.changedSinceShown
        case .failed: message = item.held && !off ? MonitorText.keepFailed : MonitorText.saveFailed
        }
        await load()
    }

    /// Opens the question before a moved file is taken off the list.
    public func askForget(_ item: MonitorFoundItem) {
        guard item.moved, !busy else { return }
        forgetting = item
    }

    public func cancelForget() { forgetting = nil }

    /// The person said yes. The file may then start, so they prove who they are first, as for Keep.
    public func forget(_ item: MonitorFoundItem) async {
        forgetting = nil
        guard item.moved, begin() else { return }
        working = true
        defer { working = false }
        if item.held || item.group == "malware", let line = await app.ownerCheck.confirm(reason: MonitorText.forgetReason).line {
            message = line
            return
        }
        switch await change({ MonitorWire.forgetRequest(id: $0, finding: item.id) }) {
        case .done: break
        case .unknownFinding: message = MonitorText.notListed
        case .changed: message = MonitorText.changedSinceShown
        case .failed: message = MonitorText.saveFailed
        }
        await load()
    }

    private func keepReason(_ item: MonitorFoundItem) -> String {
        item.started || off ? MonitorText.keepHarmfulReason : MonitorText.keepReason
    }

    /// Takes back the last Keep, while the helper still lists the file.
    public func undoKeep() async {
        guard let item = lastKept, begin() else { return }
        working = true
        defer { working = false }
        guard listed.contains(item.id) else {
            lastKept = nil
            message = MonitorText.notListed
            return
        }
        await unkeep(item, onPersonList: keptOnPersonList)
    }

    /// Stop Keeping on a kept file. The Keep may be from an earlier run of the app, so the
    /// person's list is cleared too in any case.
    public func holdAgain(_ item: MonitorFoundItem) async {
        guard begin() else { return }
        working = true
        defer { working = false }
        await unkeep(item, onPersonList: true)
    }

    private func unkeep(_ item: MonitorFoundItem, onPersonList: Bool) async {
        guard !item.moved else { return }
        let last = lastKept?.id == item.id
        let changed = await change({ MonitorWire.unkeepRequest(id: $0, finding: item.id) })
        if changed == .unknownFinding {
            if last { lastKept = nil }
            message = MonitorText.notListed
        } else {
            if changed != .done { message = MonitorText.undoFailed } else if last { lastKept = nil }
            // Also after a failure: the helper holds the file again then, and a scan must not hide it.
            if onPersonList {
                let p = newProtection()
                await p.removeKeep(ProtectKeepEntry(sha256: item.sha256, path: item.path))
                if p.keepFailure != nil { message = MonitorText.undoFailed }
                else if last { keptOnPersonList = false }
            }
        }
        await load()
    }
}

import Foundation
import Observation

/// How long the engine keeps the ids of a list of snapshots.
public let snapshotListLife: TimeInterval = 15 * 60

/// The words of the Maintenance page. The engine's own words are used wherever it sends them.
public enum MaintenanceText {
    public static let title = "Maintenance"
    public static let lead = "Small repairs for your Mac. Nothing here runs on its own."
    public static let running = "Running..."
    public static let reading = "Reading..."
    public static let neverRun = "Last run: not yet."
    public static let needsHelper = "The DNS cache, the Spotlight index and the snapshots need Preen's administrator helper. Launch Services works without it."
    public static let noHelper = "The helper is not available, so nothing was run."
    public static let notSent = "Preen could not send the request. Nothing was run."
    public static let lost = "The answer was lost, so Preen does not know whether the task ran."
    public static let spotlightOff = "Spotlight is turned off for this disk, so there is no index to build."
    public static let spotlightUnknown = "Preen cannot tell whether Spotlight is on, so it does not build the index again."
    public static let spotlightTitle = "Build the Spotlight index again?"
    public static let spotlightWarning = "Until the index is ready, which can take hours, a search may miss files."
    public static let spotlightYes = "Build Index"

    public static let memoryTitle = "Free up memory"
    public static let memoryLine = "This is on the Memory page."
    public static let memoryButton = "Open Memory"

    public static let snapshotsTitle = "Time Machine local snapshots"
    public static let snapshotsIntro = "Copies of this disk that macOS keeps on the disk itself. Deleting one frees its space."
    public static let noSnapshots = "No local snapshots were found."
    public static let unreadable = "The local snapshots could not be read."
    public static let limit = "At most \(MaintenanceLimits.pick) snapshots can be deleted at once."
    public static let tooOld = "This list is older than 15 minutes. List the snapshots again."
    public static let listAgain = "List Again"
    public static let deleting = "Deleting..."
    public static let noUndo = "This cannot be undone. Files that are only in these snapshots are gone for good. Backups on your Time Machine disk stay."
    public static let everyDisk = "Each date is deleted on every mounted disk."
    public static let snapshotsNotSent = "Preen could not send the request. Nothing was deleted."
    public static let snapshotsNoHelper = "The helper is not available, so nothing was deleted."
    public static let snapshotsLost = "The answer was lost, so some snapshots may be deleted. Look at the list again."
    public static let noLongerCurrent = "This list is no longer current. Nothing was deleted. Look at the list again."
    public static let unknownRow = "Preen does not know whether it was deleted."

    public static let quitTask = "Preen waits up to 2 minutes for the task, then quits."
    public static let quitSnapshots = "Preen stops after the snapshot it is deleting, then quits."
    public static let stop = "Stop"

    public static func name(_ task: MaintenanceTask) -> String {
        switch task {
        case .launchServices: "Launch Services"
        case .dns: "DNS cache"
        case .spotlight: "Spotlight index"
        }
    }

    public static func what(_ task: MaintenanceTask) -> String {
        switch task {
        case .launchServices: "Rebuilds the list macOS keeps of which app opens which file."
        case .dns: "Empties the list of web addresses this Mac remembers."
        case .spotlight: "Builds the search index of this disk again."
        }
    }

    public static func helps(_ task: MaintenanceTask) -> String {
        switch task {
        case .launchServices: "Helps when Open With shows old or double entries. Your default apps stay."
        case .dns: "Helps when a website moved and this Mac still goes to the old place."
        case .spotlight: "Helps when a search misses files that you know are there."
        }
    }

    public static func takes(_ task: MaintenanceTask) -> String {
        switch task {
        case .launchServices: "Takes up to 5 minutes."
        case .dns: "Takes a few seconds."
        case .spotlight: "Starts in seconds. Building can take hours."
        }
    }

    public static func button(_ task: MaintenanceTask) -> String {
        switch task {
        case .launchServices: "Rebuild the Open With List"
        case .dns: "Clear Web Addresses"
        case .spotlight: "Rebuild Spotlight Index"
        }
    }

    public static func lastRun(_ date: Date?) -> String {
        date.map { "Last run: \($0.formatted(date: .abbreviated, time: .shortened))." } ?? neverRun
    }

    public static func count(_ n: Int) -> String { n == 1 ? "1 snapshot" : "\(n) snapshots" }
    public static func deleteButton(_ n: Int) -> String { n == 0 ? "Delete Snapshots" : n == 1 ? "Delete 1 Snapshot" : "Delete \(n) Snapshots" }
    public static let oldestFirst = "Oldest First"
    public static let newestFirst = "Newest First"
    public static let searchPrompt = "Search by date"
    public static let noMatch = "No snapshot matches the search."
    public static func chosen(_ n: Int) -> String { n == 0 ? "Choose the snapshots to delete." : "\(count(n)) selected." }
    public static func confirmTitle(_ n: Int) -> String { "Delete \(count(n))?" }
    public static func summary(gone: Int, of total: Int) -> String {
        gone == 0 ? "No snapshot is known to be deleted." : "Deleted \(gone) of \(count(total))."
    }

    /// The line of one result. Only `gone` may say deleted.
    public static func result(_ row: SnapshotsDeleteDone.Row) -> String {
        if !row.message.isEmpty { return row.message }
        return switch row.state {
        case .gone: "The snapshot is deleted."
        case .stillThere: "The snapshot is still there."
        case .notListed: "It was not in the list any more."
        case .unknown: unknownRow
        }
    }

    /// The date of a snapshot (year, month, day, time) in the person's format. The wire gives a local time with no
    /// zone, so it is read and written in the same fixed zone: nothing moves it, not even a clock change. A text of
    /// another shape is shown as it came.
    public static func date(_ wire: String, locale: Locale = .current) -> String {
        let parts = wire.split(separator: "-", omittingEmptySubsequences: false)
        let fixed = TimeZone(secondsFromGMT: 0)!
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = fixed
        guard parts.count == 4, parts.map(\.count) == [4, 2, 2, 6],
              let y = Int(parts[0]), let mo = Int(parts[1]), let d = Int(parts[2]), let t = Int(parts[3]),
              let at = calendar.date(from: DateComponents(year: y, month: mo, day: d, hour: t / 10000,
                                                          minute: t / 100 % 100, second: t % 100))
        else { return wire }
        let f = DateFormatter()
        f.locale = locale
        f.timeZone = fixed
        f.dateFormat = "d MMMM yyyy, HH:mm:ss"
        return f.string(from: at)
    }
}

/// What the last run of one task said.
public struct MaintenanceResult: Equatable, Sendable {
    public var state: MaintenanceDone.State
    public var message: String
}

/// The Maintenance page. The state is read when the person opens the page. Every task that needs the helper, and
/// every deletion, asks who the person is first. One thing runs at a time.
@MainActor @Observable
public final class MaintenanceModel {
    public enum Question: Equatable, Sendable { case spotlight, snapshots }

    public private(set) var reading = false
    /// True once a state of the Mac was read.
    public private(set) var loaded = false
    /// Why the state could not be read, or why the snapshots could not.
    public private(set) var note = ""
    public private(set) var spotlight: MaintenanceState.Spotlight = .unknown
    /// Newest first.
    public private(set) var snapshots: [LocalSnapshot] = []
    public private(set) var picked: Set<String> = []
    public private(set) var stale = false
    public private(set) var running: MaintenanceTask?
    public private(set) var deleting = false
    /// True once the person asked the running deletion to stop.
    public private(set) var stopping = false
    /// True while the system asks who the person is.
    public private(set) var asking = false
    public private(set) var question: Question?
    /// True once the question about snapshots has been on screen long enough to be read.
    public private(set) var armed = false
    public private(set) var results: [MaintenanceTask: MaintenanceResult] = [:]
    /// A quiet line about the last try of a task that ran nothing.
    public private(set) var lines: [MaintenanceTask: String] = [:]
    /// The same for the snapshots.
    public private(set) var snapshotLine: String?
    /// The result of the last deletion.
    public private(set) var report: [SnapshotsDeleteDone.Row]?
    public private(set) var engineGone: String?
    public var helperReady = false

    @ObservationIgnored public var helperModel: @MainActor () -> HelperModel? = { nil }
    @ObservationIgnored public var onRestart: (@MainActor () async -> Void)?
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let ownerCheck: any OwnerCheck
    @ObservationIgnored private let preferences: Preferences
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private var listedAt = Date.distantPast
    /// The id of the deletion that waits for its answer: what a cancel names.
    @ObservationIgnored private var deleteID: String?
    @ObservationIgnored private var confirmedAt = Date.distantPast
    /// Grows with each new read: an answer of an older one is dropped.
    @ObservationIgnored private var reads = 0
    /// Grows with each withdrawn question or proof: nothing is sent for an older one.
    @ObservationIgnored private var asks = 0

    public init(client: any EngineService, ownerCheck: any OwnerCheck = NoOwnerCheck(), preferences: Preferences,
                now: @escaping @Sendable () -> Date = { Date() }) {
        self.client = client; self.ownerCheck = ownerCheck; self.preferences = preferences; self.now = now
    }

    public var isRunning: Bool { running != nil || deleting }
    public var isBusy: Bool { isRunning || asking }
    public var canRestart: Bool { onRestart != nil }
    public var quitText: String { deleting ? MaintenanceText.quitSnapshots : MaintenanceText.quitTask }
    public func lastRun(_ task: MaintenanceTask) -> Date? { preferences.maintenanceRuns[task] }
    public var pickedSnapshots: [LocalSnapshot] { snapshots.filter { picked.contains($0.id) } }
    public var canPick: Bool { !isBusy && !reading && !stale && question == nil && engineGone == nil }
    public var canDelete: Bool { canPick && helperReady && !picked.isEmpty }
    /// Seconds until the list is too old.
    public var secondsLeft: TimeInterval { max(0, snapshotListLife - now().timeIntervalSince(listedAt)) }

    public func canRun(_ task: MaintenanceTask) -> Bool {
        guard !isBusy, question == nil, engineGone == nil else { return false }
        if task == .launchServices { return true }
        if task == .spotlight, reading || spotlight != .on { return false }
        return helperReady
    }

    /// Why the Spotlight button cannot be pressed, when the reason is Spotlight itself.
    public var spotlightReason: String? {
        if reading { return MaintenanceText.reading }
        return switch spotlight {
        case .on: nil
        case .off: MaintenanceText.spotlightOff
        case .unknown: MaintenanceText.spotlightUnknown
        }
    }

    public func engineDidExit() {
        engineGone = EngineText.stopped
        withdraw()
    }

    public func restart() async { await onRestart?() }

    // MARK: Reading

    /// The page came on screen.
    public func opened() async {
        guard !isBusy, question == nil else { return }
        report = nil
        snapshotLine = nil
        await load()
    }

    public func load() async {
        guard !reading, !isBusy, question == nil, engineGone == nil else { return }
        await read()
    }

    private struct NoAnswer: Error {}

    private func read() async {
        reads += 1
        let g = reads
        reading = true
        picked = []
        let at = now()
        do {
            let state = try await ask()
            guard g == reads else { return }
            apply(state, at: at)
        } catch {
            guard g == reads else { return }
            spotlight = .unknown
            snapshots = []
            loaded = false
            note = Self.words(error) ?? MaintenanceText.unreadable
        }
        reading = false
    }

    private func ask() async throws -> MaintenanceState {
        let call = try await client.maintenanceState()
        for try await event in call.events {
            switch event {
            case .maintenanceState(let s): return s
            case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
            default: break
            }
        }
        throw NoAnswer()
    }

    private func apply(_ state: MaintenanceState, at: Date) {
        listedAt = at
        loaded = true
        stale = false
        spotlight = state.spotlight
        note = state.note
        snapshots = state.snapshots.sorted { $0.date > $1.date }
        picked = []
    }

    private static func words(_ error: Error) -> String? {
        guard case .engine(_, let message)? = error as? EngineError, !message.isEmpty else { return nil }
        return DisplayText.safe(message)
    }

    /// Drops the picks of a list that is too old for the engine.
    public func refreshAge() {
        guard loaded, !stale, !reading, !deleting, !snapshots.isEmpty, secondsLeft <= 0 else { return }
        picked = []
        stale = true
        if question == .snapshots { question = nil }
    }

    public func toggle(_ id: String) {
        refreshAge()
        guard canPick, snapshots.contains(where: { $0.id == id }) else { return }
        snapshotLine = nil
        if picked.remove(id) == nil, picked.count < MaintenanceLimits.pick { picked.insert(id) }
    }

    // MARK: The questions

    /// Takes a question back, also while the proof is open: nothing is sent after this.
    public func withdraw() {
        asks += 1
        asking = false
        question = nil
    }

    public func back() {
        guard !asking else { return }
        question = nil
    }

    public func askDelete() {
        refreshAge()
        guard canDelete else { return }
        snapshotLine = nil
        report = nil
        armed = false
        confirmedAt = now()
        question = .snapshots
    }

    public func refreshArming() {
        if question == .snapshots, now().timeIntervalSince(confirmedAt) >= ModuleModel.armAfter { armed = true }
    }

    /// The proof of the person. False when nothing may be sent; `refused` takes the line of a refusal.
    private func prove(_ reason: String, refused: (String) -> Void) async -> Bool {
        let a = asks
        asking = true
        let check = await ownerCheck.confirm(reason: reason)
        guard a == asks else { return false }
        asking = false
        guard let line = check.line else { return true }
        question = nil
        refused(line)
        return false
    }

    // MARK: Tasks

    /// The button of a task.
    public func run(_ task: MaintenanceTask) async {
        guard canRun(task) else { return }
        lines[task] = nil
        switch task {
        case .launchServices: await send(task)
        case .spotlight: question = .spotlight
        case .dns:
            guard await prove(OwnerText.flushDNS, refused: { lines[task] = $0 }) else { return }
            guard helperReady else { lines[task] = MaintenanceText.noHelper; return }
            await send(task)
        }
    }

    /// The yes to the question about Spotlight.
    public func rebuildSpotlight() async {
        guard question == .spotlight, !asking else { return }
        guard await prove(OwnerText.rebuildSpotlight, refused: { lines[.spotlight] = $0 }) else { return }
        guard question == .spotlight else { return }
        question = nil
        guard helperReady else { lines[.spotlight] = MaintenanceText.noHelper; return }
        guard spotlight == .on else { return }
        await send(.spotlight)
    }

    private func send(_ task: MaintenanceTask) async {
        running = task
        results[task] = nil
        defer { running = nil }
        let call: EngineCall
        do { call = try await client.maintenanceRun(task: task) } catch {
            results[task] = MaintenanceResult(state: .failed, message: MaintenanceText.notSent)
            return
        }
        let lost = MaintenanceResult(state: .unknown, message: MaintenanceText.lost)
        do {
            for try await event in call.events {
                switch event {
                case .maintenanceDone(let done) where done.task == task:
                    results[task] = MaintenanceResult(state: done.state, message: done.message)
                    if done.state == .done || done.state == .partial { preferences.noteMaintenanceRun(task, at: now()) }
                    return
                case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
                default: break
                }
            }
            results[task] = lost
        } catch {
            guard case .engine(let code, _)? = error as? EngineError else { results[task] = lost; return }
            switch code {
            case "no-helper": lines[task] = MaintenanceText.noHelper
            case "busy": lines[task] = Self.words(error) ?? MaintenanceText.notSent
            case "maintenance-failed":
                results[task] = MaintenanceResult(state: .failed, message: Self.words(error) ?? MaintenanceText.lost)
            default: results[task] = MaintenanceResult(state: .unknown, message: Self.words(error) ?? MaintenanceText.lost)
            }
        }
    }

    // MARK: Deleting snapshots

    /// The button of the confirmation: the proof of the person first, then the request, once.
    public func delete() async {
        refreshArming()
        refreshAge()
        guard question == .snapshots, !asking, armed else { return }
        let count = picked.count
        guard await prove(OwnerText.deleteSnapshots(count), refused: { snapshotLine = $0 }) else { return }
        // The proof can take long: the list and the helper are asked again.
        refreshAge()
        guard question == .snapshots else { return }
        question = nil
        guard helperReady else { snapshotLine = MaintenanceText.snapshotsNoHelper; return }
        let asked = pickedSnapshots
        guard !asked.isEmpty else { return }
        stopping = false
        deleting = true
        await sendDelete(asked)
        deleteID = nil
        deleting = false
        stopping = false
    }

    /// The Stop button, and "Stop and Quit": the snapshot being deleted is finished and no further one starts. The
    /// answer still comes. A task cannot be stopped.
    public func cancel() async {
        guard deleting, !stopping else { return }
        stopping = true
        // Without an id the request is on its way out: it is cancelled as soon as it is.
        if let id = deleteID { try? await client.cancel(id) }
    }

    private func sendDelete(_ asked: [LocalSnapshot]) async {
        let call: EngineCall
        do { call = try await client.snapshotsDelete(ids: asked.map(\.id)) } catch {
            snapshotLine = MaintenanceText.snapshotsNotSent
            return
        }
        deleteID = call.id
        if stopping { try? await client.cancel(call.id) }
        do {
            for try await event in call.events {
                switch event {
                case .snapshotsDeleteDone(let done):
                    deleteID = nil
                    // One row for each date that was asked for. One the answer leaves out counts as unknown.
                    report = asked.map { s in
                        var row = done.results.first { $0.id == s.id }
                            ?? SnapshotsDeleteDone.Row(id: s.id, date: s.date, state: .unknown, message: "")
                        row.date = s.date
                        return row
                    }
                    await read()
                    return
                case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
                default: break
                }
            }
            snapshotLine = MaintenanceText.snapshotsLost
        } catch {
            if case .engine(let code, _)? = error as? EngineError {
                switch code {
                // Refused before the list was used up: the picks stay.
                case "no-helper": snapshotLine = MaintenanceText.snapshotsNoHelper; return
                case "busy": snapshotLine = Self.words(error) ?? MaintenanceText.snapshotsNotSent; return
                case "unknown-local-snapshot": snapshotLine = MaintenanceText.noLongerCurrent
                default: snapshotLine = Self.words(error) ?? MaintenanceText.snapshotsLost
                }
            } else {
                snapshotLine = MaintenanceText.snapshotsLost
            }
        }
        await read()
    }
}

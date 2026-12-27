import Foundation
import Observation

/// Where the screen's waits come from: the refresh every two seconds and the
/// end of the time Force Quit is offered. The app uses the system clock;
/// tests hand in a clock they move by hand.
public protocol MemoryTicker: Sendable {
    /// Returns after `duration`, or throws when the waiting task is cancelled.
    func sleep(_ duration: Duration) async throws
}

public struct SystemTicker: MemoryTicker {
    public init() {}
    public func sleep(_ duration: Duration) async throws { try await Task.sleep(for: duration) }
}

/// One snapshot of the machine's memory, as the screen shows it.
public struct MemorySnapshot: Equatable, Sendable {
    /// The engine's name for the snapshot. A quit names it.
    public var id: String
    public var taken: String
    public var stats: MemoryStats
    public var rows: [MemoryRow]
    public var unread: Int
}

/// What the last quit came to, with the figures around it from the engine.
public struct QuitOutcome: Equatable, Sendable {
    public var rowID: String
    public var name: String
    public var state: String
    public var force: Bool
    /// The sentence, in the command line's words.
    public var text: String
    public var before: MemoryStats?
    public var after: MemoryStats?
}

/// What the last Free up came to.
public struct FreeOutcome: Equatable, Sendable {
    public enum Kind: Equatable, Sendable {
        /// Emptied; the figures are the engine's, when it read them.
        case done
        /// The engine is not an administrator's. Not a failure.
        case needsAdmin
        /// Refused or failed for another reason.
        case notEmptied
    }
    public var kind: Kind
    public var text: String
    public var detail: String
    public var before: MemoryStats?
    public var after: MemoryStats?
}

/// Force Quit is offered for one row after a quit that left it running.
public struct ForceOffer: Equatable, Sendable {
    public var rowID: String
    public var name: String
    public var bundleID: String
    public var offeredAt: Date
}

/// Logic of the Memory screen. It sends `memory`, `quit` and `free` requests
/// and keeps what the engine says; it holds no rule of its own about which
/// app may be quit. It never has more than one request in flight.
@MainActor
@Observable
public final class MemoryModel {
    public enum Dialog: Equatable, Sendable {
        case quit(MemoryRow)
        case force(MemoryRow)

        public var row: MemoryRow {
            switch self { case .quit(let r), .force(let r): r }
        }

        public var isForce: Bool {
            if case .force = self { true } else { false }
        }
    }

    public enum Activity: Equatable, Sendable {
        case idle
        /// A quit or a free is being sent: it has not reached the engine yet.
        case sending
        /// The list is read again after a quit or a free; nothing else starts.
        case rereading
        /// A quit was sent and waits for the app; the engine waits up to ten seconds.
        case quitting(name: String, force: Bool)
        /// A free was sent.
        case freeing
    }

    /// How often the list is read while the screen is shown.
    public static let refreshEvery: Duration = .seconds(2)
    /// How long after a "still running" Force Quit may be asked for. The
    /// engine allows two minutes; after that the app must be asked to quit again.
    public static let forceWindow: TimeInterval = 120

    public private(set) var snapshot: MemorySnapshot?
    /// Set when the figures could not be read; the last snapshot stays.
    public private(set) var readFailure: String?
    public private(set) var dialog: Dialog?
    public private(set) var activity: Activity = .idle
    public private(set) var outcome: QuitOutcome?
    public private(set) var forceOffer: ForceOffer?
    public private(set) var freeOutcome: FreeOutcome?
    /// A problem with the last quit or free that is not an outcome: the
    /// request failed or was cancelled, or the list was out of date.
    public private(set) var notice: String?
    public private(set) var pointerOverList = false
    public private(set) var visible = false
    /// Set once the engine has exited: nothing more is asked.
    public private(set) var engineGone: String?
    /// Set by the window's model: restarts Preen's helper and every screen with it.
    @ObservationIgnored public var onRestart: (@MainActor () async -> Void)?
    /// True when a restart is on offer: the model knows how to ask for one.
    public var canRestart: Bool { onRestart != nil }
    /// Restarts Preen's helper. Every screen starts again.
    public func restart() async { await onRestart?() }

    @ObservationIgnored private var dialogShownAt: Date?
    /// Touched by `refreshArming()` so a view reading `canConfirm` redraws.
    public private(set) var armingTick = 0
    /// Touched when the time to force ends, so a view reading `availableForce` redraws.
    public private(set) var forceTick = 0

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let ticker: any MemoryTicker
    @ObservationIgnored private var loop: Task<Void, Never>?
    @ObservationIgnored private var forceExpiry: Task<Void, Never>?
    /// The read whose answer is wanted; nil when none is. A quit or a free
    /// sets it to nil, so the answer of a read that was in flight is dropped.
    @ObservationIgnored private var readToken: Int?
    @ObservationIgnored private var readCounter = 0
    @ObservationIgnored private var pauseWatch: Task<Void, Never>?
    /// True once the list has been paused under the pointer for ten seconds.
    public private(set) var listPausedLong = false
    /// How long the pointer may rest on the list before the screen says it is paused.
    public static let pausedNoticeAfter: Duration = .seconds(10)

    public init(client: any EngineService, now: @escaping @Sendable () -> Date = { Date() },
                ticker: any MemoryTicker = SystemTicker()) {
        self.client = client; self.now = now; self.ticker = ticker
    }

    // MARK: The one read in flight

    /// True while a read of the list waits for the engine. At most one does.
    public var requestInFlight: Bool { readToken != nil }

    // MARK: Showing and refreshing

    /// The screen came into view: read the list now and then every two seconds.
    public func screenAppeared() {
        visible = true
        guard loop == nil else { return }
        loop = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                await self.refresh()
                do { try await self.ticker.sleep(Self.refreshEvery) } catch { return }
            }
        }
    }

    /// The screen was left: no more requests are made.
    public func screenLeft() {
        visible = false
        loop?.cancel()
        loop = nil
        setPointerOverList(false)
        // A confirmation belongs to the list that was on screen; it does not
        // wait for the person to come back.
        cancelDialog()
    }

    /// The pointer is over the list. The list does not refresh meanwhile, so a
    /// row does not move under a click.
    public func setPointerOverList(_ over: Bool) {
        guard pointerOverList != over else { return }
        pointerOverList = over
        pauseWatch?.cancel()
        pauseWatch = nil
        listPausedLong = false
        guard over else { return }
        let ticker = self.ticker
        pauseWatch = Task { [weak self] in
            do { try await ticker.sleep(Self.pausedNoticeAfter) } catch { return }
            self?.listPausedLong = true
        }
    }

    /// True when a refresh may be sent now.
    public var refreshAllowed: Bool {
        visible && !pointerOverList && dialog == nil && activity == .idle && readToken == nil && engineGone == nil
    }

    /// Reads the list again, when the screen is visible, no dialog is open, the
    /// pointer is not over the list and no other request is waiting.
    public func refresh() async {
        guard refreshAllowed else { return }
        await fetch()
    }

    /// Reads the list again whatever the pointer does. Never a second request
    /// at once.
    func fetch() async {
        guard engineGone == nil, readToken == nil else { return }
        readCounter += 1
        let mine = readCounter
        readToken = mine
        defer { if readToken == mine { readToken = nil } }
        do {
            let call = try await client.memory()
            // A read that is cancelled (the screen was left) tells the engine to stop.
            defer { if Task.isCancelled { Task { try? await client.cancel(call.id) } } }
            var answered = false
            for try await ev in call.events {
                // The answer of a read that a quit or a free has dropped is ignored.
                guard readToken == mine else { continue }
                switch ev {
                case .memory(let m): answered = true; apply(m)
                case .error(let e): answered = true; readFailure = Self.readError(e)
                default: break
                }
            }
            if !answered, readToken == mine, !Task.isCancelled { readFailure = MemoryText.unread }
        } catch {
            if readToken == mine, !Task.isCancelled { readFailure = Self.describe(error) }
        }
    }

    private func apply(_ m: MemoryEvent) {
        readFailure = nil
        // A dialog is about the list on screen: it stays as it is until the
        // dialog is closed.
        if dialog != nil { return }
        snapshot = MemorySnapshot(id: m.snapshot, taken: m.taken, stats: m.stats, rows: m.rows, unread: m.unread)
        if let offer = forceOffer, !m.rows.contains(where: { $0.id == offer.rowID }) { dropForce() }
    }

    private static func readError(_ e: ErrorEvent) -> String {
        e.code == "cancelled" ? "The request was cancelled." : "The memory figures could not be read: \(e.message)"
    }

    private static func describe(_ error: Error) -> String {
        if let e = error as? EngineError {
            switch e {
            case .engine(_, let m): return "The memory figures could not be read: \(DisplayText.safe(m))"
            case .engineExited: return EngineText.stopped
            default: break
            }
        }
        return EngineText.helperUnreachable
    }

    /// Called when the engine process ends without being asked to.
    public func engineDidExit(_ e: EngineExit) {
        engineGone = EngineText.stopped
        loop?.cancel(); loop = nil
        dropForce()
    }

    // MARK: Quit

    /// True when the row may be asked to quit: the engine marks it quittable
    /// and nothing else is going on. The engine decides again when asked.
    public func canQuit(_ row: MemoryRow) -> Bool {
        row.quittable && activity == .idle && dialog == nil && engineGone == nil
    }

    /// Opens the confirmation for one row of the list on screen.
    public func askToQuit(_ row: MemoryRow) {
        guard canQuit(row), snapshot?.rows.contains(where: { $0.id == row.id }) == true else { return }
        notice = nil
        showDialog(.quit(row))
    }

    /// Force Quit is offered only for a row that stayed running after a
    /// quit, within the time the engine allows, while the row is on the list.
    public var availableForce: ForceOffer? {
        _ = forceTick
        guard let offer = forceOffer, activity == .idle, engineGone == nil,
              now().timeIntervalSince(offer.offeredAt) < Self.forceWindow,
              snapshot?.rows.contains(where: { $0.id == offer.rowID }) == true else { return nil }
        return offer
    }

    /// Opens the second, separate confirmation for Force Quit.
    public func askToForce() {
        guard dialog == nil, let offer = availableForce, let row = snapshot?.rows.first(where: { $0.id == offer.rowID }) else { return }
        notice = nil
        showDialog(.force(row))
    }

    private func showDialog(_ d: Dialog) {
        dialog = d
        dialogShownAt = now()
    }

    /// Closes the confirmation. Nothing is sent.
    public func cancelDialog() {
        dialog = nil
        dialogShownAt = nil
    }

    /// True once the confirmation has been on screen for `ModuleModel.armAfter`,
    /// so a double click cannot answer it by accident.
    public var canConfirm: Bool {
        _ = armingTick
        guard dialog != nil, let t = dialogShownAt else { return false }
        return now().timeIntervalSince(t) >= ModuleModel.armAfter
    }

    /// The view calls this when the arming time is over.
    public func refreshArming() { armingTick += 1 }

    /// Sends the quit the open confirmation asks for, naming the snapshot on
    /// screen, and waits for the engine's answer.
    public func confirmDialog() async {
        guard let d = dialog, canConfirm, let snap = snapshot, activity == .idle, engineGone == nil else { return }
        let force: Bool
        switch d { case .quit: force = false; case .force: force = true }
        if force {
            // The time may have run out while the confirmation was open.
            guard availableForce?.rowID == d.row.id else {
                dialog = nil; dialogShownAt = nil
                notice = "Force Quit is no longer offered for \(d.row.name). Ask it to quit again."
                return
            }
        }
        let row = d.row
        dialog = nil
        dialogShownAt = nil
        notice = nil
        outcome = nil
        // The request goes out at once. A read that is in flight is dropped,
        // so the quit never waits behind it.
        readToken = nil
        activity = .sending
        let readAgain = await sendQuit(snapshot: snap.id, row: row, force: force)
        if readAgain { await reread(always: true) } else { await reread(always: false) }
    }

    /// Sends one quit and keeps its outcome. Returns true when the list should
    /// be read again at once.
    private func sendQuit(snapshot: String, row: MemoryRow, force: Bool) async -> Bool {
        let label = MemoryText.label(name: row.name)
        let verb = force ? "force quit" : "quit"
        var readAgain = false
        do {
            let call = try await client.quit(snapshot: snapshot, row: row.id, force: force)
            // Only now has the request been sent: the screen waits for the app.
            activity = .quitting(name: row.name, force: force)
            var answered = false
            for try await ev in call.events {
                switch ev {
                case .quitDone(let q):
                    answered = true
                    readAgain = record(q, row: row, label: label)
                case .error(let e):
                    answered = true
                    switch e.code {
                    case "unknown-snapshot", "unknown-row":
                        notice = MemoryText.outOfDate
                        readAgain = true
                    case "cancelled":
                        notice = "The request was cancelled before anything was asked of \(label)."
                    default:
                        notice = "The request to \(verb) \(label) failed. \(MemoryText.reasonWords(e.code, detail: e.message))"
                    }
                default: break
                }
            }
            if !answered { notice = "Preen's helper ended the request to \(verb) \(label) without an answer. Look at the list before asking again." }
        } catch {
            notice = "The request to \(verb) \(label) did not get an answer. \(Self.describeFailure(error))"
        }
        return readAgain
    }

    private static func describeFailure(_ error: Error) -> String {
        if let e = error as? EngineError, case .engine(_, let m) = e { return DisplayText.safe(m) }
        if let e = error as? EngineError, case .engineExited = e { return EngineText.stopped }
        return EngineText.helperUnreachable
    }

    /// Keeps the outcome of a quit. Returns true when the list should be read
    /// again at once.
    private func record(_ q: QuitDoneEvent, row: MemoryRow, label: String) -> Bool {
        let text = MemoryText.quitOutcome(q, label: label)
        outcome = QuitOutcome(rowID: row.id, name: row.name, state: q.state, force: q.force, text: text,
                              before: q.before, after: q.after)
        switch q.state {
        case "still-running" where !q.force:
            forceOffer = ForceOffer(rowID: row.id, name: row.name, bundleID: row.bundleID, offeredAt: now())
            scheduleForceExpiry()
        default:
            dropForce()
        }
        // A refusal because the list or the app changed means the list is old.
        return q.state == "refused" && (q.reason == "stale" || q.reason == "changed")
    }

    private func scheduleForceExpiry() {
        forceExpiry?.cancel()
        let ticker = self.ticker
        forceExpiry = Task { [weak self] in
            do { try await ticker.sleep(.seconds(Self.forceWindow)) } catch { return }
            self?.forceTimeEnded()
        }
    }

    private func forceTimeEnded() {
        forceOffer = nil
        forceExpiry = nil
        forceTick += 1
    }

    private func dropForce() {
        forceOffer = nil
        forceExpiry?.cancel()
        forceExpiry = nil
        forceTick += 1
    }

    /// Reads the list again after a quit or a free, whether or not the pointer
    /// is over it.
    /// While it runs nothing else starts, so a Quit cannot be asked on a list
    /// that has just been called old.
    private func reread(always: Bool) async {
        guard (always || visible), dialog == nil, engineGone == nil else { activity = .idle; return }
        activity = .rereading
        await fetch()
        activity = .idle
    }

    // MARK: Free up

    /// Sends `free`. When the engine is not an administrator's the answer is a
    /// plain statement of that, not an error.
    public func freeUp() async {
        guard activity == .idle, dialog == nil, engineGone == nil else { return }
        readToken = nil
        activity = .sending
        notice = nil
        freeOutcome = nil
        // With a ready helper the engine empties the cache there, as administrator: the owner is asked first.
        if restores?.helperReady == true {
            let line = await ownerCheck.confirm(reason: OwnerText.freeMemory).line
            if let line {
                notice = line
                activity = .idle
                return
            }
        }
        await sendFree()
        await reread(always: false)
    }

    /// Set by the window's model: the helper's state, which decides whether `free` is done as administrator.
    @ObservationIgnored public var restores: RootRestoreModel?
    @ObservationIgnored public var ownerCheck: any OwnerCheck = NoOwnerCheck()

    private func sendFree() async {
        do {
            let call = try await client.free()
            activity = .freeing
            var answered = false
            for try await ev in call.events {
                switch ev {
                case .freeDone(let f):
                    answered = true
                    freeOutcome = Self.keep(f)
                case .error(let e):
                    answered = true
                    notice = e.code == "cancelled"
                        ? "The request was cancelled before anything was run."
                        : "The file cache was not emptied. \(MemoryText.reasonWords(e.code, detail: e.message))"
                default: break
                }
            }
            if !answered { notice = "Preen's helper ended the request without an answer. The file cache may not have been emptied." }
        } catch {
            notice = "The file cache may not have been emptied. \(Self.describeFailure(error))"
        }
    }

    private static func keep(_ f: FreeDoneEvent) -> FreeOutcome {
        if f.state == "refused", f.reason == "needs-root" {
            return FreeOutcome(kind: .needsAdmin, text: MemoryText.needsAdmin, detail: "", before: nil, after: nil)
        }
        return FreeOutcome(kind: f.state == "done" ? .done : .notEmptied, text: MemoryText.freeOutcome(f),
                           detail: f.state == "done" ? f.detail : "", before: f.before, after: f.after)
    }

    /// Clears the outcome and the notice the person has read.
    public func dismissMessages() {
        outcome = nil
        freeOutcome = nil
        notice = nil
        dropForce()
    }
}

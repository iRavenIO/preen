import Foundation
import Observation

/// One reading of the startup items, as the screen shows it.
public struct StartupSnapshot: Equatable, Sendable {
    /// The engine's name for the snapshot. A change names it.
    public var id: String
    public var taken: String
    public var rows: [StartupRowBody]
    public var notes: StartupNotes
}

/// The result of the last change, in words.
public struct StartupOutcome: Equatable, Sendable {
    public var rowID: String
    public var action: StartupAction
    /// done, refused or failed.
    public var state: String
    public var text: String
    /// The engine's own detail line, or "".
    public var detail: String
    /// Where the file went, for a removal, or "".
    public var trashedTo: String
    /// "administrator" when the helper made the change.
    public var by: String = ""
    /// What the helper did, in order, as it says it. Shown under a disclosure.
    public var steps: [String] = []
    /// The files the helper moved to the Trash and its records of those moves: each can be put back.
    public var moved: [String] = []
    public var records: [String] = []
    public var restore: RestoreFacts?

    /// The moved files as results of the helper, so that the Restore views take them: one for each record.
    public var restorable: [ItemOutcome] {
        guard by == "administrator", state == "done", action == .remove else { return [] }
        return records.enumerated().map { i, record in
            ItemOutcome(itemID: "\(rowID)-\(i)", path: i < moved.count ? moved[i] : "", state: "trashed", reason: "", bytes: restore?.bytes ?? 0,
                        trashedTo: trashedTo, by: "administrator", record: record, restore: restore)
        }
    }
}

/// A confirmation that waits for the person: one action on one row.
public struct StartupPending: Equatable, Sendable {
    public var row: StartupRowBody
    public var action: StartupAction
}

/// One section of the list with the rows that pass the filters.
public struct StartupSectionRows: Equatable, Sendable {
    public var section: StartupText.Section
    public var rows: [StartupRowBody]
}

/// The one confirmation of the batch: the broken rows it removes, by name and
/// program, as listed when it was asked.
public struct StartupBatch: Equatable, Sendable {
    public var rows: [StartupRowBody]
    public var title: String { StartupText.batchTitle(rows.count) }
    public var button: String { StartupText.batchButton(rows.count) }
    public var lines: [String] { StartupText.batchLines(rows) }
}

/// What one row of the batch came to.
public struct StartupBatchOutcome: Equatable, Sendable, Identifiable {
    public var rowID: String
    /// done, refused, failed or not-run.
    public var state: String
    public var text: String
    public var detail: String
    public var trashedTo: String
    public var id: String { rowID }
}

/// Logic of the Startup screen. It sends `startup` and `startup_change`
/// requests and keeps what the engine says. It holds no rule of its own about
/// which item may be changed: the engine's `change` and `why_not` decide, and
/// the engine checks again when a change is asked. A request names a snapshot
/// and a row id, never a path or a label, and a real change (`dry_run` false)
/// goes out only after the person has confirmed it. It never has more than one
/// request in flight.
@MainActor
@Observable
public final class StartupModel {
    public enum Activity: Equatable, Sendable {
        case idle
        /// The list is being read.
        case reading
        /// A change was sent and waits for the engine.
        case changing(name: String, action: StartupAction)
        /// The batch "Remove N Broken Items" is going: one row after another.
        case removingBroken(done: Int, total: Int, name: String)
        /// The reset of the background items list: the owner check, then the request.
        case resetting
    }

    public private(set) var snapshot: StartupSnapshot? { didSet { sectionsCache = nil } }
    /// Set when the list could not be read; the last snapshot stays.
    public private(set) var readFailure: String?
    public private(set) var pending: StartupPending?
    public private(set) var activity: Activity = .idle
    public private(set) var outcome: StartupOutcome?
    /// A problem that is not an outcome: the request failed, was cancelled, or
    /// the list was out of date.
    public private(set) var notice: String?
    /// Set once the engine has exited: nothing more is asked.
    public private(set) var engineGone: String?
    /// Set by the window's model: restarts Preen's helper and every screen with it.
    @ObservationIgnored public var onRestart: (@MainActor () async -> Void)?
    /// True when a restart is on offer: the model knows how to ask for one.
    public var canRestart: Bool { onRestart != nil }
    /// Restarts Preen's helper. Every screen starts again.
    public func restart() async { await onRestart?() }

    public private(set) var visible = false
    /// True when the engine's hello listed `startup-root`: only then rows of the helper are taken in. Set by the window's model.
    public var rootEnabled = false
    /// Puts back what the helper moved. Nil where there is none: no Restore is offered.
    @ObservationIgnored public var restores: RootRestoreModel?
    /// The confirmation of the batch, while it waits for the person.
    public private(set) var batchPending: StartupBatch?
    /// What each row of the last batch came to, in the order they were sent.
    public private(set) var batchOutcomes: [StartupBatchOutcome] = []
    /// When the list on screen is the Overview's, the time it was taken from.
    public private(set) var fromOverviewAt: Date?
    @ObservationIgnored private var skipNextRead = false
    /// Called when a batch has moved rows out of the list it was started on:
    /// the snapshot's name and the ids of the rows that were removed. The app
    /// hands them to the Overview, which took the same list.
    @ObservationIgnored var onBatchRemoved: (@MainActor (_ snapshot: String, _ rows: Set<String>) -> Void)?
    /// Called once a change or a batch removed at least one startup item, from any list. The app asks the Overview
    /// to scan its Startup part again.
    @ObservationIgnored var onRemoved: (@MainActor () -> Void)?
    @ObservationIgnored private var batchStopRequested = false

    public var filter: StartupText.Filter = .all
    public var search = ""
    public var sort: StartupText.Sort = .name

    @ObservationIgnored private var shownAt: Date?
    /// Touched by `refreshArming()` so a view reading `canConfirm` redraws.
    public private(set) var armingTick = 0

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let now: @Sendable () -> Date

    /// Asked before a change the helper makes, and before a reset of the list.
    @ObservationIgnored public var ownerCheck: any OwnerCheck = NoOwnerCheck()

    public init(client: any EngineService, now: @escaping @Sendable () -> Date = { Date() }) {
        self.client = client; self.now = now
    }

    // MARK: Showing and reading

    /// The screen came into view: read the list, unless it shows the list of the Overview's present summary. Refresh
    /// still reads.
    public func screenAppeared() async {
        visible = true
        // A list handed over by the Overview is shown as it is, with no new read.
        if skipNextRead { skipNextRead = false; return }
        if fromOverviewAt != nil && overviewListCurrent { return }
        await load()
    }

    /// True while the list on screen is the one of the Overview's present summary. It ends when the Overview's
    /// summary stops being the one to show (a new scan, a run, Start Over, a failure).
    @ObservationIgnored private var overviewListCurrent = false

    /// The Overview's summary stopped being the one to show: the next appearance reads the list again.
    func overviewListReleased() { overviewListCurrent = false }

    /// True while the list on screen is the one of the Overview's present summary.
    var showsOverviewList: Bool { fromOverviewAt != nil && overviewListCurrent }

    /// True when a sidebar choice may hand this screen the Overview's list taken at `scannedAt`: nothing is going or
    /// asked, and the screen has no list of its own read (none at all, or an older list of the Overview).
    func canTakeOverviewList(scannedAt: Date) -> Bool {
        guard activity == .idle, pending == nil, batchPending == nil, !resetPending, engineGone == nil else { return false }
        guard snapshot != nil else { return true }
        guard let at = fromOverviewAt else { return false }
        return !overviewListCurrent || at < scannedAt
    }

    /// Shows the startup list the Overview took, with no new read. The screen
    /// opens on the Broken filter when `openOnBroken` is set. Refused while a
    /// change, a read or a confirmation is going on.
    @discardableResult
    public func adopt(snapshot list: OverviewStartupList, at: Date, openOnBroken: Bool = false) -> Bool {
        guard activity == .idle, pending == nil, batchPending == nil, engineGone == nil else { return false }
        snapshot = StartupSnapshot(id: list.snapshot, taken: list.taken, rows: list.rows, notes: list.notes)
        readFailure = nil
        outcome = nil; notice = nil; batchOutcomes = []
        filter = openOnBroken ? .broken : .all
        fromOverviewAt = at
        overviewListCurrent = true
        // A screen that is already showing is not going to appear again: nothing is left to skip.
        skipNextRead = !visible
        return true
    }

    /// The screen was left. A read that is going stops with the screen's task; nothing else is cancelled. A batch or
    /// a question blocks the sidebar, so leaving never meets one.
    public func screenLeft() {
        visible = false
    }

    public var busy: Bool { activity != .idle }

    /// True while the batch "Remove N Broken Items" is going.
    public var isRemovingBroken: Bool {
        if case .removingBroken = activity { return true }
        return false
    }

    /// Reads the list again. Never while another request waits.
    public func load() async {
        guard activity == .idle, pending == nil, engineGone == nil else { return }
        activity = .reading
        await read()
        activity = .idle
    }

    /// One read of the list. The caller holds the activity. A read that is cancelled (the screen was left) says nothing
    /// and tells the engine to stop; a new read starts with no old note.
    private func read() async {
        readFailure = nil
        var answered = false
        var callID: String?
        do {
            let call = try await client.startup()
            callID = call.id
            for try await ev in call.events {
                switch ev {
                case .startup(let s):
                    answered = true
                    readFailure = nil
                    // A confirmation is about the list on screen: it stays
                    // as it is until it is closed, and a new snapshot waits.
                    if pending == nil && batchPending == nil {
                        // Rows of the helper count only when the engine said it can carry them.
                        let rows = rootEnabled ? s.rows : s.rows.filter { !StartupText.isRoot($0) }
                        snapshot = StartupSnapshot(id: s.snapshot, taken: s.taken, rows: rows, notes: s.notes)
                        fromOverviewAt = nil
                    }
                case .error(let e):
                    answered = true
                    if Task.isCancelled { break }
                    readFailure = e.code == "cancelled"
                        ? "The request was cancelled."
                        : "The startup items could not be read: \(StartupText.stopped(e.message))"
                default: break
                }
            }
            if Task.isCancelled { await stopRead(callID); return }
            if !answered { readFailure = StartupText.unreadList }
        } catch {
            if Task.isCancelled { await stopRead(callID); return }
            readFailure = "The startup items could not be read: \(StartupText.stopped(Self.describe(error)))"
        }
    }

    /// A cancelled read: no note, and the engine is told to stop.
    private func stopRead(_ id: String?) async {
        readFailure = nil
        if let id { try? await client.cancel(id) }
    }

    private static func describe(_ error: Error) -> String {
        if let e = error as? EngineError {
            switch e {
            case .engine(_, let m): return DisplayText.safe(m)
            case .engineExited: return EngineText.stopped
            default: break
            }
        }
        return EngineText.helperUnreachable
    }

    /// Called when the engine process ends without being asked to.
    public func engineDidExit(_ e: EngineExit) {
        engineGone = EngineText.stopped
        pending = nil
        batchPending = nil
        shownAt = nil
    }

    // MARK: The list as shown

    /// The sections with the rows that pass the filter and the search, in the
    /// chosen order. A section with no rows is left out.
    public var sections: [StartupSectionRows] {
        guard let rows = snapshot?.rows else { return [] }
        let key = SectionsKey(filter: filter, sort: sort, search: search)
        if let c = sectionsCache, c.key == key { return c.value }
        sectionRuns += 1
        let words = search.lowercased().split(whereSeparator: { $0.isWhitespace }).map(String.init)
        let shown = rows.filter { Self.passes($0, filter: filter) && Self.matches($0, words: words) }
        let made = StartupText.Section.allCases.compactMap { sec -> StartupSectionRows? in
            let inSection = shown.filter { StartupText.section(of: $0) == sec }
            return inSection.isEmpty ? nil : StartupSectionRows(section: sec, rows: ordered(inSection))
        }
        sectionsCache = (key, made)
        return made
    }

    private struct SectionsKey: Equatable { var filter: StartupText.Filter; var sort: StartupText.Sort; var search: String }
    /// The list as shown, kept until the snapshot, the filter, the sort or the search changes.
    @ObservationIgnored private var sectionsCache: (key: SectionsKey, value: [StartupSectionRows])?
    /// How many times the list was really filtered and sorted, for tests.
    @ObservationIgnored public private(set) var sectionRuns = 0

    /// The number of rows the engine listed, whatever the filters say.
    public var total: Int { snapshot?.rows.count ?? 0 }

    public static func passes(_ r: StartupRowBody, filter: StartupText.Filter) -> Bool {
        switch filter {
        case .all: true
        case .on: r.enabled == "on"
        case .off: r.enabled == "off"
        case .broken: r.broken || r.programState == "missing"
        }
    }

    /// Every word of the search is found in the name, label, app, bundle id or
    /// program of the row.
    public static func matches(_ r: StartupRowBody, words: [String]) -> Bool {
        if words.isEmpty { return true }
        let hay = ([StartupText.name(r), r.label, r.appName, r.app, r.program, r.script] + r.apps)
            .joined(separator: " ").lowercased()
        return words.allSatisfy { hay.contains($0) }
    }

    private func ordered(_ rows: [StartupRowBody]) -> [StartupRowBody] {
        func byName(_ a: StartupRowBody, _ b: StartupRowBody) -> Bool {
            let x = StartupText.name(a), y = StartupText.name(b)
            let c = x.localizedCaseInsensitiveCompare(y)
            if c != .orderedSame { return c == .orderedAscending }
            let l = a.label.localizedCaseInsensitiveCompare(b.label)
            return l == .orderedSame ? a.id < b.id : l == .orderedAscending
        }
        switch sort {
        case .name:
            return rows.sorted(by: byName)
        case .app:
            return rows.sorted { a, b in
                // Rows with an app come first, ordered by app; the rest follow.
                if a.appName.isEmpty != b.appName.isEmpty { return !a.appName.isEmpty }
                let c = a.appName.localizedCaseInsensitiveCompare(b.appName)
                return c == .orderedSame ? byName(a, b) : c == .orderedAscending
            }
        }
    }

    // MARK: Confirmation

    /// True when a change may be asked for this row now: the controls are
    /// offered and nothing else is going on.
    public var canAsk: Bool { activity == .idle && pending == nil && batchPending == nil && !resetPending && engineGone == nil }

    /// Opens the confirmation for one action on one row of the list on
    /// screen. Nothing is sent. An action the row's controls do not offer is
    /// ignored, so a stale button cannot start it.
    public func ask(_ action: StartupAction, _ row: StartupRowBody) {
        guard canAsk, let s = snapshot, let current = s.rows.first(where: { $0.id == row.id }) else { return }
        guard current == row, Self.offers(StartupText.control(current), action) else { return }
        notice = nil
        pending = StartupPending(row: current, action: action)
        shownAt = now()
    }

    /// True when the controls allow the action.
    public static func offers(_ control: StartupText.Control, _ action: StartupAction) -> Bool {
        switch control {
        case .person(let toggle, let remove), .root(let toggle, let remove):
            return action == .remove ? remove : toggle == action
        default:
            return false
        }
    }

    /// Closes the confirmation. Nothing is sent.
    public func cancelPending() {
        pending = nil
        shownAt = nil
    }

    /// True once the confirmation has been on screen for `ModuleModel.armAfter`,
    /// so a double click cannot answer it by accident.
    public var canConfirm: Bool {
        _ = armingTick
        guard pending != nil, let t = shownAt, activity == .idle, engineGone == nil else { return false }
        return now().timeIntervalSince(t) >= ModuleModel.armAfter
    }

    /// The view calls this when the arming time is over.
    public func refreshArming() { armingTick += 1 }

    // MARK: The change

    /// Sends the change the open confirmation asks for, naming the snapshot
    /// on screen and the row, with `dry_run` false. Then the list is read
    /// again, whatever the answer was.
    public func confirm() async {
        guard let p = pending, canConfirm, let snap = snapshot else { return }
        let name = StartupText.name(p.row)
        // A row the helper acts on needs the owner's word first. On a refusal the confirmation stays as it was.
        if case .root = StartupText.control(p.row) {
            activity = .changing(name: name, action: p.action)
            let line = await ownerCheck.confirm(reason: OwnerText.changeStartup).line
            activity = .idle
            // Cancel stays active while the check is open: then nothing is sent.
            guard pending == p, engineGone == nil else { return }
            if let line {
                notice = line
                shownAt = now()
                return
            }
        }
        pending = nil
        shownAt = nil
        notice = nil
        outcome = nil
        activity = .changing(name: name, action: p.action)
        let stale = await send(snapshot: snap.id, p: p, name: name)
        if p.action == .remove, outcome?.rowID == p.row.id, outcome?.state == "done" { onRemoved?() }
        activity = .reading
        await read()
        // The list is said to be read again only once it was.
        if stale { notice = readFailure == nil ? StartupText.outOfDateRead : StartupText.outOfDate }
        activity = .idle
    }

    private func send(snapshot: String, p: StartupPending, name: String) async -> Bool {
        var answered = false
        var stale = false
        do {
            let call = try await client.startupChange(snapshot: snapshot, row: p.row.id, action: p.action, dryRun: false)
            for try await ev in call.events {
                switch ev {
                case .startupDone(let d):
                    answered = true
                    stale = record(d, p: p, name: name)
                case .error(let e):
                    answered = true
                    switch e.code {
                    case "unknown-snapshot", "unknown-row":
                        stale = true
                    case "cancelled":
                        notice = "The request was cancelled before anything was changed."
                    default:
                        notice = StartupText.changeFailed(code: e.code, message: e.message)
                    }
                default: break
                }
            }
            if !answered {
                notice = StartupText.noAnswer
            }
        } catch {
            notice = "The change did not get an answer: \(StartupText.stopped(Self.describe(error))) Look at the list below before you try again."
        }
        return stale
    }

    /// Keeps the outcome. Returns true when the list is old.
    private func record(_ d: StartupDoneEvent, p: StartupPending, name: String) -> Bool {
        if StartupText.isOutOfDate(d) { return true }
        let text = StartupText.outcome(d, name: name)
        outcome = StartupOutcome(rowID: p.row.id, action: p.action, state: d.state,
                                 text: text,
                                 detail: StartupText.detailLine(d, text: text), trashedTo: d.trashedTo,
                                 by: d.by, steps: d.steps.map(StartupText.visible), moved: d.moved.map(StartupText.visible),
                                 records: d.records, restore: d.restore)
        return false
    }

    /// Clears the messages the person has read.
    public func dismissMessages() {
        outcome = nil
        notice = nil
        batchOutcomes = []
    }

    // MARK: Reset the background items list

    /// How the last reset ended. `warning` is true only for "unknown": the Mac may have changed.
    public struct ResetOutcome: Equatable, Sendable {
        public var text: String
        public var warning: Bool
    }

    /// The confirmation of the reset, while it waits for the person.
    public private(set) var resetPending = false
    public private(set) var resetOutcome: ResetOutcome?
    /// True once macOS refused a reset in this run of the window: the reset is not offered again.
    public private(set) var resetRefused = false

    /// True when a broken row is on the list and macOS offers no supported way to remove it one by one.
    /// The engine must also offer the helper's rows (`startup-root`).
    public var offersReset: Bool {
        guard rootEnabled, !resetRefused, let s = snapshot else { return false }
        return s.rows.contains { Self.passes($0, filter: .broken) && !Self.offers(StartupText.control($0), .remove) }
    }

    /// Opens the confirmation of the reset. Nothing is sent.
    public func askReset() {
        guard canAsk, offersReset else { return }
        notice = nil; outcome = nil; resetOutcome = nil
        resetPending = true
        shownAt = now()
    }

    /// Closes the confirmation of the reset. Nothing is sent.
    public func cancelReset() {
        guard resetPending else { return }
        resetPending = false
        shownAt = nil
    }

    /// True once the confirmation has been on screen for `ModuleModel.armAfter`.
    public var canConfirmReset: Bool {
        _ = armingTick
        guard resetPending, let t = shownAt, activity == .idle, engineGone == nil else { return false }
        return now().timeIntervalSince(t) >= ModuleModel.armAfter
    }

    /// The person's yes to the reset: the owner check first, then `startup_reset` with `dry_run` false.
    /// A refusal sends nothing and the confirmation stays as it was.
    public func confirmReset() async {
        guard canConfirmReset else { return }
        activity = .resetting
        let line = await ownerCheck.confirm(reason: OwnerText.resetBackgroundItems).line
        guard resetPending, engineGone == nil else { activity = .idle; return }
        if let line {
            activity = .idle
            notice = line
            shownAt = now()
            return
        }
        resetPending = false
        shownAt = nil
        notice = nil
        resetOutcome = await sendReset()
        // The list is read again, whatever the answer was: a reset can change what the rows say.
        if resetOutcome?.text != StartupResetText.unsupported { activity = .reading; await read() }
        activity = .idle
    }

    private func sendReset() async -> ResetOutcome {
        func quiet(_ t: String) -> ResetOutcome { ResetOutcome(text: t, warning: false) }
        do {
            let call = try await client.startupReset(dryRun: false)
            for try await ev in call.events {
                switch ev {
                case .startupResetDone(let d):
                    guard !d.dryRun else { return quiet(StartupResetText.noAnswer) }
                    switch d.outcome {
                    case "done": return quiet(StartupResetText.done + " " + StartupResetText.notUndoable)
                    case "failed": return quiet(StartupResetText.failed(exitCode: d.exitCode, message: d.message))
                    case "refused":
                        resetRefused = true
                        return quiet(StartupResetText.refused)
                    case "unknown": return ResetOutcome(text: StartupResetText.unknown, warning: true)
                    default: return quiet(StartupResetText.noAnswer)
                    }
                case .error(let e):
                    if e.code == "unsupported" { return quiet(StartupResetText.unsupported) }
                    if e.code == "cancelled" { return quiet("The request was cancelled before anything was changed.") }
                    return quiet(StartupText.changeFailed(code: e.code, message: e.message))
                default: break
                }
            }
            return quiet(StartupResetText.noAnswer)
        } catch let e as EngineError {
            if case .engine(let code, _) = e, code == "unsupported" { return quiet(StartupResetText.unsupported) }
            return quiet(StartupResetText.noAnswer)
        } catch {
            return quiet(StartupResetText.noAnswer)
        }
    }

    // MARK: Removing every broken item

    /// True for a row the batch may remove: a broken launch agent in your own
    /// folder that you can change, with no lock, whose app is gone or that has
    /// none. This is the Overview's rule; the engine
    /// checks each row again when it is asked.
    public static func isBatchRemovable(_ r: StartupRowBody) -> Bool {
        // A row of the helper is changed on its own, with its own result and a new list after it: it is not in the batch.
        guard !StartupText.isPreenOwn(r), !StartupText.isRoot(r), passes(r, filter: .broken), r.state == "ok", r.app.isEmpty, r.apps.isEmpty, r.locks.isEmpty else { return false }
        return offers(StartupText.control(r), .remove)
    }

    /// The rows the batch would remove: the removable broken rows on screen
    /// under the Broken filter and the search. Empty under any other filter.
    public var removableBrokenRows: [StartupRowBody] {
        guard filter == .broken else { return [] }
        return sections.flatMap(\.rows).filter(Self.isBatchRemovable)
    }

    /// The label of the batch button, or nil when there is nothing to remove.
    public var batchButtonTitle: String? {
        let n = removableBrokenRows.count
        return n == 0 ? nil : StartupText.batchButton(n)
    }

    /// Opens the one confirmation of the batch. Nothing is sent.
    public func askRemoveBroken() {
        guard canAsk else { return }
        let rows = removableBrokenRows
        guard !rows.isEmpty else { return }
        notice = nil; outcome = nil; batchOutcomes = []
        batchPending = StartupBatch(rows: rows)
        shownAt = now()
    }

    /// Closes the confirmation of the batch. Nothing is sent.
    public func cancelBatch() {
        guard batchPending != nil else { return }
        batchPending = nil
        shownAt = nil
    }

    /// True once the batch confirmation has been on screen for `ModuleModel.armAfter`.
    public var canConfirmBatch: Bool {
        _ = armingTick
        guard batchPending != nil, let t = shownAt, activity == .idle, engineGone == nil else { return false }
        return now().timeIntervalSince(t) >= ModuleModel.armAfter
    }

    /// Asks the batch to stop before its next row. The row being changed is
    /// not interrupted; the rows after it are not sent.
    public func stopBatch() { if case .removingBroken = activity { batchStopRequested = true } }

    /// Sends one `startup_change` with action remove for each row the
    /// confirmation listed, one after another, naming the snapshot on screen
    /// and the row, with `dry_run` false. A row that is not in the list on
    /// screen, or has changed since, is not sent. The list is read again at the end.
    public func confirmRemoveBroken() async {
        guard let batch = batchPending, canConfirmBatch, let snap = snapshot else { return }
        batchPending = nil
        shownAt = nil
        notice = nil
        outcome = nil
        batchOutcomes = []
        batchStopRequested = false
        let total = batch.rows.count
        var staleList = false
        var outcomes: [StartupBatchOutcome] = []
        var changedRows = 0
        for (i, row) in batch.rows.enumerated() {
            let name = StartupText.name(row)
            if batchStopRequested || engineGone != nil || staleList {
                let why = staleList ? "the list turned out to be out of date" : "the batch was stopped before it"
                outcomes.append(StartupBatchOutcome(rowID: row.id, state: "not-run",
                    text: "\(name) was not reached: \(why).", detail: "", trashedTo: ""))
                continue
            }
            // Only a row of the list on screen, as it was confirmed, is sent.
            guard let current = snap.rows.first(where: { $0.id == row.id }), current == row, Self.isBatchRemovable(current) else {
                outcomes.append(StartupBatchOutcome(rowID: row.id, state: "not-run",
                    text: "\(name) was not sent: it is not as it was listed.", detail: "", trashedTo: ""))
                continue
            }
            activity = .removingBroken(done: i, total: total, name: name)
            let (o, stale) = await removeOne(snapshot: snap.id, row: current, name: name)
            outcomes.append(o)
            batchOutcomes = outcomes
            if stale { staleList = true }
            if o.state == "refused" && !stale { changedRows += 1 }
        }
        batchOutcomes = outcomes
        let removed = Set(outcomes.filter { $0.state == "done" }.map(\.rowID))
        if !removed.isEmpty {
            onBatchRemoved?(snap.id, removed)
            onRemoved?()
        }
        activity = .reading
        await read()
        if staleList {
            notice = readFailure == nil ? StartupText.outOfDateRead : StartupText.outOfDate
        } else if changedRows > 0 {
            notice = StartupText.batchChanged(changedRows, read: readFailure == nil)
        }
        activity = .idle
    }

    /// One remove of the batch. Returns what it came to and whether the whole
    /// list turned out to be old, which ends the batch. A row that changed is
    /// refused on its own and the batch goes on with the next one.
    private func removeOne(snapshot: String, row: StartupRowBody, name: String) async -> (StartupBatchOutcome, Bool) {
        func make(_ state: String, _ text: String, detail: String = "", trashedTo: String = "") -> StartupBatchOutcome {
            StartupBatchOutcome(rowID: row.id, state: state, text: text, detail: detail, trashedTo: trashedTo)
        }
        do {
            let call = try await client.startupChange(snapshot: snapshot, row: row.id, action: .remove, dryRun: false)
            var result: StartupBatchOutcome?
            var stale = false
            for try await ev in call.events {
                switch ev {
                case .startupDone(let d):
                    let text = StartupText.outcome(d, name: name)
                    result = make(d.state, text, detail: StartupText.detailLine(d, text: text), trashedTo: d.trashedTo)
                case .error(let e):
                    switch e.code {
                    case "unknown-snapshot":
                        stale = true
                        result = make("refused", "\(name) was not changed. \(StartupText.outOfDate)")
                    case "unknown-row":
                        result = make("refused", "\(name) was not changed. \(StartupText.reason("changed"))")
                    case "cancelled":
                        result = make("failed", "\(name) was not changed: the request was cancelled.")
                    default:
                        result = make("failed", "\(name): \(StartupText.changeFailed(code: e.code, message: e.message))")
                    }
                default: break
                }
            }
            return (result ?? make("failed", "\(name): \(StartupText.noAnswer)"), stale)
        } catch {
            return (make("failed", "\(name): no answer came: \(StartupText.stopped(Self.describe(error))) Look at the list below before you try again."), false)
        }
    }
}

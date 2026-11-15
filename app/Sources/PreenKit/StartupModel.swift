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
    }

    public private(set) var snapshot: StartupSnapshot?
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
    public private(set) var visible = false

    public var filter: StartupText.Filter = .all
    public var search = ""
    public var sort: StartupText.Sort = .name

    @ObservationIgnored private var shownAt: Date?
    /// Touched by `refreshArming()` so a view reading `canConfirm` redraws.
    public private(set) var armingTick = 0

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let now: @Sendable () -> Date

    public init(client: any EngineService, now: @escaping @Sendable () -> Date = { Date() }) {
        self.client = client; self.now = now
    }

    // MARK: Showing and reading

    /// The screen came into view: read the list.
    public func screenAppeared() async {
        visible = true
        await load()
    }

    /// The screen was left. A confirmation does not wait for the person to
    /// come back.
    public func screenLeft() {
        visible = false
        cancelPending()
    }

    public var busy: Bool { activity != .idle }

    /// Reads the list again. Never while another request waits.
    public func load() async {
        guard activity == .idle, pending == nil, engineGone == nil else { return }
        activity = .reading
        await read()
        activity = .idle
    }

    /// One read of the list. The caller holds the activity.
    private func read() async {
        var answered = false
        do {
            let call = try await client.startup()
            for try await ev in call.events {
                switch ev {
                case .startup(let s):
                    answered = true
                    readFailure = nil
                    // A confirmation is about the list on screen: it stays
                    // as it is until it is closed, and a new snapshot waits.
                    if pending == nil {
                        snapshot = StartupSnapshot(id: s.snapshot, taken: s.taken, rows: s.rows, notes: s.notes)
                    }
                case .error(let e):
                    answered = true
                    readFailure = e.code == "cancelled"
                        ? "The request was cancelled."
                        : "The startup items could not be read: \(e.message)"
                default: break
                }
            }
            if !answered { readFailure = "The engine ended the request without a list." }
        } catch {
            readFailure = "The startup items could not be read: \(Self.describe(error))"
        }
    }

    private static func describe(_ error: Error) -> String {
        if let e = error as? EngineError {
            switch e {
            case .engine(_, let m): return m
            case .engineExited: return "Preen's engine has stopped."
            default: return "\(e)"
            }
        }
        return error.localizedDescription
    }

    /// Called when the engine process ends without being asked to.
    public func engineDidExit(_ e: EngineExit) {
        engineGone = "Preen's engine has stopped, so nothing more can be read or asked."
        pending = nil
        shownAt = nil
    }

    // MARK: The list as shown

    /// The sections with the rows that pass the filter and the search, in the
    /// chosen order. A section with no rows is left out.
    public var sections: [StartupSectionRows] {
        guard let rows = snapshot?.rows else { return [] }
        let words = search.lowercased().split(whereSeparator: { $0.isWhitespace }).map(String.init)
        let shown = rows.filter { Self.passes($0, filter: filter) && Self.matches($0, words: words) }
        return StartupText.Section.allCases.compactMap { sec in
            let inSection = shown.filter { StartupText.section(of: $0) == sec }
            return inSection.isEmpty ? nil : StartupSectionRows(section: sec, rows: ordered(inSection))
        }
    }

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
    public var canAsk: Bool { activity == .idle && pending == nil && engineGone == nil }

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
        guard case .person(let toggle, let remove) = control else { return false }
        return action == .remove ? remove : toggle == action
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
        pending = nil
        shownAt = nil
        notice = nil
        outcome = nil
        let name = StartupText.name(p.row)
        activity = .changing(name: name, action: p.action)
        let stale = await send(snapshot: snap.id, p: p, name: name)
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
                notice = "The engine ended the request without an answer. Look at the list before trying again."
            }
        } catch {
            notice = "The change did not get an answer: \(Self.describe(error)) Look at the list before trying again."
        }
        return stale
    }

    /// Keeps the outcome. Returns true when the list is old.
    private func record(_ d: StartupDoneEvent, p: StartupPending, name: String) -> Bool {
        if StartupText.isOutOfDate(d) { return true }
        outcome = StartupOutcome(rowID: p.row.id, action: p.action, state: d.state,
                                 text: StartupText.outcome(d, name: name),
                                 detail: StartupText.capitalised(StartupText.visible(d.detail)), trashedTo: d.trashedTo)
        return false
    }

    /// Clears the messages the person has read.
    public func dismissMessages() {
        outcome = nil
        notice = nil
    }
}

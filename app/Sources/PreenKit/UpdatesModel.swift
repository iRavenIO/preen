import Foundation
import Observation

/// One update that runs.
public struct UpdateRun: Equatable, Sendable {
    public var id: String
    public var name: String
    public var step: UpdateStep = .download
    public var done: Int64 = 0
    public var total: Int64 = 0
    /// True once the person asked to stop it.
    public var stopping = false

    /// The share of the download in percent, when it is known.
    public var share: Int? {
        step == .download && total > 0 ? min(100, Int(Double(done) / Double(total) * 100)) : nil
    }
    /// Cancel works until the app is asked to quit.
    public var canCancel: Bool { !stopping && (step == .download || step == .check || step == .waiting) }
}

/// The Updates page. Nothing is asked until the person presses the button or turned the daily run on: the check and the
/// update are the only parts of Preen that make the engine use the internet. The result lives as long as this model.
@MainActor @Observable
public final class UpdatesModel {
    public private(set) var rows: [UpdateRow] = []
    /// True once a list was received.
    public private(set) var checked = false
    public private(set) var cut = false
    public private(set) var dropped = 0
    public private(set) var checking: UpdatesProgress?
    /// Why the last check gave no list.
    public private(set) var problem: String?
    public private(set) var leftovers: [UpdateLeftover] = []
    /// The row whose confirmation is open.
    public private(set) var question: UpdateRow?
    public private(set) var running: UpdateRun?
    /// What became of each update, until the next list.
    public private(set) var results: [String: UpdateDone] = [:]
    /// A quiet line under a row about a try that was not run.
    public private(set) var lines: [String: String] = [:]
    /// The names of apps whose state is not known. A restart of the engine keeps them.
    public private(set) var lost: [String]
    /// The groups that are open: every group, until the person closes one.
    public private(set) var openGroups: Set<UpdateState> = Set(UpdateState.allCases)
    public private(set) var engineGone: String?

    public let canInstall: Bool

    @ObservationIgnored public var onRestart: (@MainActor () async -> Void)?
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private var checkID: String?
    @ObservationIgnored private var updateID: String?
    @ObservationIgnored private var stopCheck = false
    /// Set when a quit was accepted: nothing starts after it.
    @ObservationIgnored private var closed = false

    public init(client: any EngineService, canInstall: Bool, lost: [String] = []) {
        self.client = client; self.canInstall = canInstall; self.lost = lost
    }

    public var isChecking: Bool { checking != nil }
    public var isUpdating: Bool { running != nil }
    public var canRestart: Bool { onRestart != nil }
    public func restart() async { await onRestart?() }

    public var canCheck: Bool { !isChecking && !isUpdating && question == nil && !closed && engineGone == nil }

    /// The newer versions that are not installed yet. Nil before the first check.
    public var newerCount: Int? {
        checked ? rows.filter { $0.state == .newer && results[$0.id]?.state != .installed }.count : nil
    }

    public func rows(_ state: UpdateState) -> [UpdateRow] { rows.filter { $0.state == state } }

    /// What is searched for, and the order of the rows. The page sets them; nothing else reads them.
    public var query = ""
    public var sort = ReviewSort.name

    public func matches(_ row: UpdateRow) -> Bool { query.isEmpty || row.name.localizedCaseInsensitiveContains(query) }

    /// The rows of a state as the page lists them: those that match the search, by name or with the largest first.
    public func shown(_ state: UpdateState) -> [UpdateRow] {
        rows(state).filter(matches).sorted {
            if sort == .size, $0.size != $1.size { return ($0.size ?? 0) > ($1.size ?? 0) }
            return $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending
        }
    }

    /// Each app was checked and is current. One that was not read or not shown counts against it.
    public var allCurrent: Bool {
        checked && !rows.isEmpty && !cut && dropped == 0 && rows.allSatisfy { $0.state == .current }
    }

    /// The heading when no row can be updated here. It never denies a newer version that a group below names.
    public var emptySummary: String {
        if allCurrent { return UpdatesText.allCurrent }
        if rows.isEmpty && dropped == 0 { return UpdatesText.noApps }
        let named: Set<UpdateState> = [.ownUpdater, .newerInApp, .needsNewerMacOS, .notForThisMac]
        return rows.contains { named.contains($0.state) } ? UpdatesText.noneToInstall : UpdatesText.noneNewer
    }
    /// Whether the row has an Update button.
    public func offersUpdate(_ row: UpdateRow) -> Bool {
        guard canInstall, row.state == .newer else { return false }
        guard let r = results[row.id] else { return true }
        return r.state == .unchanged && !UpdatesText.isOnlyInApp(r.reason)
    }

    public func canUpdate(_ row: UpdateRow) -> Bool {
        offersUpdate(row) && !isUpdating && !isChecking && !closed && engineGone == nil
    }

    public func toggle(_ group: UpdateState) {
        if openGroups.remove(group) == nil { openGroups.insert(group) }
    }

    // MARK: The check

    /// The button, and the daily run once the person turned it on (`AutoUpdates`). Nothing else calls this.
    public func check() async {
        guard canCheck else { return }
        problem = nil
        stopCheck = false
        checking = UpdatesProgress(requestID: "", done: 0, total: 0)
        defer { checking = nil; checkID = nil }
        var found: [UpdateLeftover] = []
        do {
            let call = try await client.updatesCheck()
            checkID = call.id
            if stopCheck { try? await client.cancel(call.id) }
            for try await event in call.events {
                switch event {
                case .updatesProgress(let p): checking = p
                case .updateLeftover(let l):
                    found.append(l)
                    note(l)
                case .updates(let list):
                    rows = list.apps
                    cut = list.cut
                    dropped = list.dropped
                    leftovers = Array(found.prefix(UpdatesLimits.leftovers))
                    results = [:]
                    lines = [:]
                    lost = []
                    checked = true
                    return
                case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
                default: break
                }
            }
            problem = engineGone == nil ? UpdatesText.checkFailed : nil
        } catch {
            guard engineGone == nil else { return }
            problem = switch error {
            case EngineError.engine(let code, _) where code == "cancelled": UpdatesText.cancelled
            case EngineError.engine(let code, _) where code == "updates-busy": UpdatesText.checkBusy
            case EngineError.engine(let code, _) where code == "updates-proxy": UpdatesText.proxy
            case EngineError.engine(let code, let message) where code == "busy": UpdatesText.sentence(message)
            default: UpdatesText.checkFailed
            }
        }
    }

    private func note(_ l: UpdateLeftover) {
        if leftovers.count < UpdatesLimits.leftovers, !leftovers.contains(where: { $0.path == l.path }) {
            leftovers.append(l)
        }
    }

    public func cancelCheck() async {
        guard isChecking else { return }
        stopCheck = true
        if let id = checkID { try? await client.cancel(id) }
    }

    // MARK: One update

    public func ask(_ id: String) {
        guard question == nil, let row = rows.first(where: { $0.id == id }), canUpdate(row) else { return }
        question = row
    }

    public func back() { question = nil }

    /// The yes of the confirmation: the request goes out once.
    public func confirm() async {
        guard let row = question else { return }
        question = nil
        await install(row, onlyClosed: false)
    }

    /// One update. With `onlyClosed` an app that runs is not asked to quit: its checked update waits in the engine.
    func install(_ row: UpdateRow, onlyClosed: Bool) async {
        guard canUpdate(row) else { return }
        running = UpdateRun(id: row.id, name: row.name, total: row.size ?? 0)
        results[row.id] = nil
        lines[row.id] = nil
        defer { running = nil; updateID = nil }
        let call: EngineCall
        do { call = try await client.updateInstall(id: row.id, newVersion: row.wireNewVersion, onlyClosed: onlyClosed) } catch {
            lines[row.id] = UpdatesText.notSent
            return
        }
        updateID = call.id
        if running?.stopping == true { try? await client.cancel(call.id) }
        do {
            for try await event in call.events {
                switch event {
                case .updateProgress(let p) where p.id == row.id:
                    running?.step = p.step
                    running?.done = p.done
                    running?.total = p.total
                case .updateLeftover(let l): note(l)
                case .updateDone(let done) where done.id == row.id:
                    results[row.id] = done
                    return
                case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
                default: break
                }
            }
            noAnswer()
        } catch {
            guard case .engine(let code, let message)? = error as? EngineError else { noAnswer(); return }
            switch code {
            // Refused before anything began.
            case "busy": lines[row.id] = UpdatesText.sentence(message)
            case "updates-busy": lines[row.id] = UpdatesText.checkBusy
            case "update-changed": lines[row.id] = UpdatesText.notCurrent
            case "updates-as-root", "updates-failed", "bad-request", "unsupported":
                results[row.id] = UpdateDone(id: row.id, state: .unchanged, reason: "failed")
            default: noAnswer()
            }
        }
    }

    /// The answer never came. Before the quit the app was not touched; after it nobody can say.
    private func noAnswer() {
        guard let run = running, results[run.id] == nil else { return }
        if run.step == .download || run.step == .check || run.step == .waiting {
            results[run.id] = UpdateDone(id: run.id, state: .unchanged, reason: "failed")
        } else {
            results[run.id] = UpdateDone(id: run.id, state: .unknown)
            lost.append(run.name)
        }
    }

    /// The Cancel button of a running update.
    public func cancelUpdate() async {
        guard running?.canCancel == true else { return }
        running?.stopping = true
        // Without an id the request is on its way out: it is cancelled as soon as it is.
        if let id = updateID { try? await client.cancel(id) }
    }

    /// For a quit: stops what can still be stopped.
    public func cancel() async {
        await cancelCheck()
        await cancelUpdate()
    }

    /// Nothing starts after a quit was accepted.
    public func close() { closed = true; question = nil }

    public func engineDidExit() {
        engineGone = EngineText.stopped
        question = nil
        noAnswer()
    }
}

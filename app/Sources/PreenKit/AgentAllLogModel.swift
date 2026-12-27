import CryptoKit
import Foundation
import Observation

/// The time around a chosen moment: the whole width of the window.
public enum AgentLogAround: String, CaseIterable, Sendable, Identifiable {
    case quarter, hour, three
    public var id: String { rawValue }
    var seconds: TimeInterval {
        switch self {
        case .quarter: 900
        case .hour: 3600
        case .three: 10_800
        }
    }
}

/// The time filter of the Log: a span up to now, or the time around a moment.
public enum AgentLogTime: Equatable, Sendable {
    case preset(AgentTimeFilter)
    case at
}

public enum AgentAllLogState: Equatable, Sendable {
    case logOff, loading, rows, empty, cleared, noAgents, nothingForFilter
    /// The search ran out of time before it found anything.
    case cut
    /// With a button "Try Again" (`retry()`).
    case failed(String)
}

/// One line of the list: the heading of a day, or an action.
public enum AgentAllLogLine: Equatable, Sendable, Identifiable {
    case day(Date)
    case row(String)

    public var id: String {
        switch self {
        case .day(let d): "day:\(d.timeIntervalSince1970)"
        case .row(let id): "row:" + id
        }
    }
}

/// One action as the list shows it. Every text is safe to draw.
public struct AgentAllLogRow: Equatable, Sendable, Identifiable {
    public var id: String
    public var time: Date?
    public var agent, project, projectPath, kind, rawKind, text: String
    /// "Failed", "Refused", "Running" or the duration.
    public var trailing: String
    public var failed, high: Bool
    public var reason: String
}

/// The page Log: every action of every agent, newest first, by page. New and ended actions come from the one watch
/// of `AgentLogModel`.
@MainActor @Observable
public final class AgentAllLogModel: AgentLogListener, AgentStepDetails {
    static let pageSize = 100
    static let typingPause: Duration = .milliseconds(300)
    static let searchEvery: TimeInterval = 5
    /// The most actions held. Older ones are not read then: a narrower filter finds them.
    var limit = 5000
    /// The most new actions that wait behind the pill.
    var waitingLimit = 1000

    public private(set) var text = ""
    public private(set) var inOutputs = false
    public private(set) var time = AgentLogTime.preset(.all)
    /// The chosen moment of "At a time".
    public private(set) var moment: Date
    public private(set) var around = AgentLogAround.hour
    /// Empty for every one; the engine's words.
    public private(set) var agent = ""
    public private(set) var project = ""
    public private(set) var kind = ""
    public private(set) var result = ""
    public private(set) var needsLook = false

    /// Day headings and actions, newest first.
    public private(set) var lines: [AgentAllLogLine] = []
    /// Set only when it changes, so that the page around the list is not drawn again for every new action.
    private var hasRows = false
    public private(set) var failure: String?
    public private(set) var loadingMore = false
    /// The search ran out of time.
    public private(set) var cut = false
    /// Broken lines of the record in the days read.
    public private(set) var unreadable = 0
    /// As many actions are held as may be, and there are older ones.
    public private(set) var capped = false
    /// What the last Save said.
    public private(set) var savedLine: String?
    public private(set) var saving = false
    /// The projects seen so far, for the filter's menu.
    public private(set) var projects: [String] = []

    public private(set) var selectedID: String?
    public private(set) var detail: AgentLogStepDetail?
    public private(set) var detailFailure: String?

    private var actions: [String: AgentLogAction] = [:]
    /// The ids, newest first.
    private var order: [String] = []
    private var loaded = false
    private var cleared = false
    private var older = ""
    /// New actions held back while the list is scrolled.
    private var pending: [AgentLogAction] = []
    /// More came than can wait, or than one page holds.
    private var behind = false

    @ObservationIgnored private weak var log: AgentLogModel?
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let sleep: AgentLogSleep
    @ObservationIgnored public let calendar: Calendar
    @ObservationIgnored private let tasks = AgentLogTasks()
    @ObservationIgnored private let throttle: AgentLogThrottle
    /// Counts the filters chosen; an answer for an older one is dropped.
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var typed = 0
    @ObservationIgnored private var picked = 0
    @ObservationIgnored private var from: Date?
    @ObservationIgnored private var to: Date?
    @ObservationIgnored private var days: [String: Date] = [:]
    /// Changes that came while the first page was on its way.
    @ObservationIgnored private var early: [AgentLogAction] = []
    /// A filter that waits for the typing pause; the rows are still those of the one before.
    @ObservationIgnored private var stale = false
    /// The log's count of resets when the page was left.
    @ObservationIgnored private var resetAtLeave: Int?
    @ObservationIgnored private var open = false
    @ObservationIgnored private var atTop = true

    init(log: AgentLogModel, client: any EngineService, now: @escaping @Sendable () -> Date,
         sleep: @escaping AgentLogSleep, calendar: Calendar = .current) {
        self.log = log; self.client = client; self.now = now; self.sleep = sleep; self.calendar = calendar
        moment = now()
        throttle = AgentLogThrottle(seconds: Self.searchEvery, now: now, sleep: sleep)
    }

    // MARK: States

    public var state: AgentAllLogState {
        if log?.state?.on == false { return .logOff }
        if hasRows { return .rows }
        if let failure { return .failed(failure) }
        if let failure = log?.failure, log?.state == nil { return .failed(failure) }
        if !loaded { return .loading }
        if cut { return .cut }
        if filtered { return .nothingForFilter }
        if cleared { return .cleared }
        return log?.state?.readable.isEmpty == true ? .noAgents : .empty
    }

    public var filtered: Bool {
        !text.isEmpty || inOutputs || time != .preset(.all) || !agent.isEmpty || !project.isEmpty || !kind.isEmpty
            || !result.isEmpty || needsLook
    }
    public var agents: [String] { log?.state?.readable ?? [] }
    public var hasMore: Bool { !older.isEmpty }
    public var count: Int { order.count }
    public var rowIDs: [String] { order }
    /// "12 new actions" while the list is not at the top.
    public var pill: String? {
        behind ? AgentLogText.manyNewActions : pending.isEmpty ? nil : AgentLogText.newActions(pending.count)
    }

    public func row(_ id: String) -> AgentAllLogRow? {
        guard let a = actions[id] else { return nil }
        let failed = a.result == "failed"
        let trailing: String
        if failed || a.result == "refused" || a.result == "open" {
            trailing = AgentLogText.resultName(a.result)
        } else if let start = a.start, let end = a.end, end >= start {
            trailing = AgentLogText.duration(end.timeIntervalSince(start))
        } else {
            trailing = ""
        }
        return AgentAllLogRow(
            id: a.id, time: a.start, agent: AgentLogText.line(a.agent, limit: 40),
            project: a.project.isEmpty ? "" : AgentLogText.line((a.project as NSString).lastPathComponent, limit: 60),
            projectPath: AgentLogText.line(a.project, limit: 1024), kind: AgentLogText.stepKind(a.kind),
            rawKind: a.kind, text: AgentLogText.line(a.target.isEmpty ? a.tool : a.target), trailing: trailing,
            failed: failed, high: a.look.contains { $0.high },
            reason: AgentLogText.line(a.look.map(\.why).filter { !$0.isEmpty }.joined(separator: ". ")))
    }

    // MARK: The page

    public func appeared() async {
        open = true
        atTop = true
        // A clear while the page was not open was told to nobody here.
        if let left = resetAtLeave, let now = log?.resetCount, left != now { logCleared() }
        resetAtLeave = nil
        log?.listen(self)
        if loaded, !stale {
            await showNew()
            await reread()
        } else {
            await reload()
        }
    }

    public func disappeared() {
        open = false
        resetAtLeave = log?.resetCount
        log?.unlisten(self)
        generation += 1
        typed += 1
        loadingMore = false
        throttle.cancel()
        tasks.cancel()
        closeDetail()
    }

    public func retry() async {
        failure = nil
        if let log, log.state == nil { await log.load() }
        await reload()
    }

    // MARK: Filters

    /// Asks after a short pause, so that typing sends one request.
    public func setText(_ t: String) async {
        guard t != text else { return }
        text = t
        await afterPause()
    }

    public func setMoment(_ d: Date) async {
        guard d != moment else { return }
        moment = d
        guard time == .at else { return }
        await afterPause()
    }

    private func afterPause() async {
        typed += 1
        let mine = typed
        // Answers for the old filter are dropped from now on.
        generation += 1
        loadingMore = false
        stale = true
        await tasks.run { [self] in
            do { try await sleep(Self.typingPause) } catch { return }
            guard mine == typed else { return }
            await reload()
        }
    }

    public func setInOutputs(_ on: Bool) async { await set(\.inOutputs, on) }
    public func setTime(_ t: AgentLogTime) async {
        guard t != time else { return }
        // "At a time" starts at the present.
        if t == .at { moment = now() }
        time = t
        await reload()
    }
    public func setAround(_ a: AgentLogAround) async { await set(\.around, a) }
    public func setAgent(_ a: String) async { await set(\.agent, a) }
    public func setProject(_ p: String) async { await set(\.project, p) }
    public func setKind(_ k: String) async { await set(\.kind, k) }
    public func setResult(_ r: String) async { await set(\.result, r) }
    public func setNeedsLook(_ on: Bool) async { await set(\.needsLook, on) }

    private func set<V: Equatable>(_ key: ReferenceWritableKeyPath<AgentAllLogModel, V>, _ value: V) async {
        guard self[keyPath: key] != value else { return }
        self[keyPath: key] = value
        await reload()
    }

    public func clearFilters() async {
        guard filtered else { return }
        resetFilters()
        await reload()
    }

    /// From a card of Activity: this agent, no other filter.
    public func show(agent a: String) async {
        resetFilters()
        agent = a
        await reload()
    }

    private func resetFilters() {
        text = ""; inOutputs = false; time = .preset(.all); agent = ""; project = ""; kind = ""; result = ""
        needsLook = false
        typed += 1
    }

    // MARK: The filter

    /// The filter shown: what the list is read with and what Save writes.
    var filter: AgentLogFilter {
        var f = AgentLogFilter()
        f.text = String(text.trimmingCharacters(in: .whitespacesAndNewlines).prefix(200))
        f.inEntries = inOutputs && !f.text.isEmpty
        f.agent = agent; f.project = project; f.kind = kind; f.result = result; f.needsLook = needsLook
        f.from = from; f.to = to
        return f
    }

    /// The request carries whole seconds, so the window compares with whole seconds too.
    private func setWindow() {
        func whole(_ d: Date) -> Date { Date(timeIntervalSince1970: d.timeIntervalSince1970.rounded(.down)) }
        to = nil
        switch time {
        case .at:
            from = whole(moment.addingTimeInterval(-around.seconds / 2))
            to = whole(moment.addingTimeInterval(around.seconds / 2))
        case .preset(.hour): from = whole(now().addingTimeInterval(-3600))
        case .preset(.today): from = whole(calendar.startOfDay(for: now()))
        case .preset(.week): from = whole(now().addingTimeInterval(-7 * 86_400))
        case .preset(.month): from = whole(now().addingTimeInterval(-30 * 86_400))
        case .preset(.all): from = nil
        }
    }

    /// The engine's rules (core/agentlog/store, `Filter.match`) without the text: names compare byte for byte,
    /// `from` is included and `to` is not.
    static func matches(_ f: AgentLogFilter, _ a: AgentLogAction) -> Bool {
        func same(_ want: String, _ have: String) -> Bool { want.isEmpty || want.utf8.elementsEqual(have.utf8) }
        let at = a.start ?? .distantPast
        return same(f.agent, a.agent) && same(f.project, a.project) && same(f.session, a.session)
            && same(f.kind, a.kind) && same(f.result, a.result) && (!f.needsLook || !a.look.isEmpty)
            && (f.from.map { at >= $0 } ?? true) && (f.to.map { at < $0 } ?? true)
    }

    // MARK: Reading

    private func reload() async {
        generation += 1
        loadingMore = false
        throttle.cancel()
        stale = false
        setWindow()
        clearRows()
        await tasks.run { [self] in
            if let log, log.state == nil { await log.load() }
            guard log?.isOn == true else { return }
            await readFirst()
        }
    }

    private func clearRows() {
        actions = [:]; order = []; days = [:]; lines = []; pending = []; early = []; behind = false; older = ""
        loaded = false; cleared = false; failure = nil; cut = false; unreadable = 0; capped = false
        hasRows = false
        atTop = true
        savedLine = nil
        closeDetail()
    }

    private func readFirst() async {
        let g = generation
        do {
            let answer = try await client.agentlogList(filter, limit: Self.pageSize, page: "")
            guard g == generation else { return }
            failure = nil
            cut = answer.cut
            unreadable = answer.unreadable
            loaded = true
            older = answer.next
            add(answer.actions)
            let waiting = early
            early = []
            apply(waiting)
            // With a search text only another read says which of them fit.
            if !filter.text.isEmpty, !waiting.isEmpty { logChanged(nil) }
        } catch {
            guard g == generation, !Task.isCancelled else { return }
            failure = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
        }
    }

    /// The newest page over what is shown, for a search and after the watch came back.
    private func reread() async {
        guard log?.isOn == true else { return }
        guard loaded else { return await reload() }
        let g = generation
        await tasks.run { [self] in
            // A span up to now moves with the clock.
            if time != .at { setWindow() }
            do {
                let answer = try await client.agentlogList(filter, limit: Self.pageSize, page: "")
                guard g == generation else { return }
                failure = nil
                cut = answer.cut
                unreadable = max(unreadable, answer.unreadable)
                merge(answer)
            } catch {
                guard g == generation, !Task.isCancelled else { return }
                failure = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
            }
        }
    }

    private func merge(_ answer: AgentLogList) {
        let waiting = Set(pending.map(\.id))
        let met = answer.actions.contains { actions[$0.id] != nil || waiting.contains($0.id) }
        // No action in common and older ones left: between them are some this page does not hold.
        if !order.isEmpty, !met, !answer.actions.isEmpty, !answer.next.isEmpty, !answer.cut {
            guard atTop else { behind = true; return }
            actions = [:]; order = []; days = [:]; pending = []; capped = false
            older = answer.next
        }
        if order.isEmpty { older = answer.next }
        for a in answer.actions { take(a) }
        finish()
    }

    public func loadMore() async {
        guard !older.isEmpty, !loadingMore, !capped else { return }
        loadingMore = true
        let g = generation
        let token = older
        await tasks.run { [self] in
            do {
                let answer = try await client.agentlogList(filter, limit: Self.pageSize, page: token)
                guard g == generation else { return }
                older = answer.next
                cut = answer.cut
                unreadable = max(unreadable, answer.unreadable)
                failure = nil
                for a in answer.actions where actions[a.id] == nil {
                    pending.removeAll { $0.id == a.id }
                    insert(a)
                }
                finish()
            } catch {
                guard g == generation, !Task.isCancelled else { return }
                failure = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
            }
        }
        if g == generation { loadingMore = false }
    }

    /// A row came into view: near the end the next page is read.
    public func rowAppeared(_ id: String) async {
        if !older.isEmpty, order.suffix(20).contains(id) { await loadMore() }
    }

    // MARK: Holding

    /// The engine's order: by time, ties by the first eight bytes of the SHA-256 of the id.
    private static func tie(_ id: String) -> UInt64 {
        var h = SHA256()
        h.update(data: Data(id.utf8))
        h.update(data: Data([0]))
        return h.finalize().prefix(8).reversed().reduce(0) { $0 << 8 | UInt64($1) }
    }

    private static func newer(_ a: AgentLogAction, _ b: AgentLogAction) -> Bool {
        let (x, y) = (a.start ?? .distantPast, b.start ?? .distantPast)
        return x != y ? x > y : tie(a.id) > tie(b.id)
    }

    private func insert(_ a: AgentLogAction) {
        var low = 0, high = order.count
        // A page comes in order, so most go to the end.
        if let last = order.last, let l = actions[last], Self.newer(l, a) { low = order.count }
        while low < high {
            let mid = (low + high) / 2
            if let other = actions[order[mid]], Self.newer(other, a) { low = mid + 1 } else { high = mid }
        }
        order.insert(a.id, at: low)
        actions[a.id] = a
        days[a.id] = calendar.startOfDay(for: a.start ?? .distantPast)
        if !a.project.isEmpty, !projects.contains(a.project) { projects = (projects + [a.project]).sorted() }
    }

    private func remove(_ id: String) {
        actions[id] = nil
        days[id] = nil
        order.removeAll { $0 == id }
    }

    /// A shown action changes in place. A new one comes in at its place, or waits while the reader is not at the top.
    private func take(_ a: AgentLogAction) {
        if actions[a.id] != nil {
            actions[a.id] = a
        } else if let i = pending.firstIndex(where: { $0.id == a.id }) {
            pending[i] = a
        } else {
            // One older than all that is held comes with its page.
            if !older.isEmpty || capped, let last = order.last, let l = actions[last], Self.newer(l, a) { return }
            if atTop { insert(a) } else if !behind { pending.append(a) }
            if pending.count > waitingLimit { pending = []; behind = true }
        }
    }

    private func add(_ rows: [AgentLogAction]) {
        for a in rows where actions[a.id] == nil { insert(a) }
        finish()
    }

    /// Keeps the limit and makes the lines again.
    private func finish() {
        if order.count > limit {
            for id in order[limit...] { actions[id] = nil; days[id] = nil }
            order.removeSubrange(limit...)
            capped = true
        } else if order.count == limit, !older.isEmpty {
            capped = true
        }
        var out: [AgentAllLogLine] = []
        out.reserveCapacity(order.count + 40)
        var last: Date?
        for id in order {
            if let day = days[id], day != last {
                out.append(.day(day))
                last = day
            }
            out.append(.row(id))
        }
        if out != lines { lines = out }
        if hasRows == order.isEmpty { hasRows = !order.isEmpty }
    }

    /// New and ended actions of the watch. With a search text only the engine can say whether a new one fits.
    private func apply(_ rows: [AgentLogAction]) {
        let f = filter
        for a in rows {
            if Self.matches(f, a) {
                if f.text.isEmpty || actions[a.id] != nil { take(a) }
            } else if actions[a.id] != nil {
                // It does not fit any more. Under a reader it stays, so that the list does not move.
                if atTop { remove(a.id) } else { actions[a.id] = a }
            } else {
                pending.removeAll { $0.id == a.id }
            }
        }
        finish()
    }

    public func logChanged(_ changes: AgentLogChanges?) {
        guard open else { return }
        // Midnight passed: "Today" is another day now.
        if time == .preset(.today), let from, calendar.startOfDay(for: now()) > from {
            Task { await reload() }
            return
        }
        if let changes {
            guard loaded else {
                if failure == nil { early += changes.actions }
                return
            }
            let chosen = selectedID
            let wasOpen = detail?.result == "open"
            apply(changes.actions)
            if wasOpen, let chosen, changes.actions.contains(where: { $0.id == chosen && $0.result != "open" }) {
                Task { if self.selectedID == chosen { await self.select(chosen) } }
            }
            guard !filter.text.isEmpty, !changes.actions.isEmpty else { return }
        }
        throttle.fire { [weak self] in
            guard let self, self.open else { return }
            await self.reread()
        }
    }

    public func logCleared() {
        generation += 1
        throttle.cancel()
        clearRows()
        projects = []
        loaded = true
        cleared = true
        loadingMore = false
    }

    public func logSwitched() {
        guard open, log?.isOn == true else { return }
        Task { await reload() }
    }

    // MARK: The top of the list and the pill

    /// The view says whether the list is at its top.
    public func setAtTop(_ top: Bool) async {
        atTop = top
        if top { await showNew() }
    }

    /// The pill was pressed, or the list came back to the top.
    public func showNew() async {
        atTop = true
        if behind {
            await reload()
        } else if !pending.isEmpty {
            let rows = pending
            pending = []
            add(rows)
        }
    }

    // MARK: The chosen action

    /// What the engine asks for the step of an action: a helper's action is part of the session that started it.
    private func session(of a: AgentLogAction) -> AgentLogSessionRef {
        AgentLogSessionRef(agent: a.agent, session: a.parentSession.isEmpty ? a.session : a.parentSession)
    }

    /// The session and the step "Show in Timeline" goes to.
    public var target: (ref: AgentLogSessionRef, id: String, time: Date?)? {
        guard let id = selectedID, let a = actions[id], !a.session.isEmpty else { return nil }
        return (session(of: a), id, a.start)
    }

    public func select(_ id: String) async {
        guard let a = actions[id] else { return }
        picked += 1
        let mine = picked, ref = session(of: a)
        if selectedID != id { detail = nil }
        selectedID = id
        detailFailure = nil
        await tasks.run { [self] in
            do {
                let answer = try await client.agentlogStep(agent: ref.agent, session: ref.session, id: id)
                guard mine == picked else { return }
                detail = answer
            } catch {
                guard mine == picked, !Task.isCancelled else { return }
                detailFailure = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
            }
        }
    }

    private var selectedIndex: Int? { selectedID.flatMap { order.firstIndex(of: $0) } }
    public var hasPreviousStep: Bool { selectedIndex.map { $0 + 1 < order.count || (hasMore && !capped) } ?? false }
    public var hasNextStep: Bool { selectedIndex.map { $0 > 0 } ?? false }

    /// The older action of the list.
    public func selectPrevious() async {
        guard let i = selectedIndex else { return }
        if i + 1 >= order.count { await loadMore() }
        if let i = selectedIndex, i + 1 < order.count { await select(order[i + 1]) }
    }

    /// The newer action of the list.
    public func selectNext() async {
        if let i = selectedIndex, i > 0 { await select(order[i - 1]) }
    }

    public func closeDetail() {
        picked += 1
        selectedID = nil; detail = nil; detailFailure = nil
    }

    // MARK: Save

    /// Writes what the filter shows to a file the person chose.
    public func save(format: String, to path: String) async {
        guard !saving else { return }
        saving = true
        savedLine = nil
        do {
            let answer = try await client.agentlogExport(filter, format: format, path: path)
            savedLine = AgentLogText.saved(answer.count, to: path)
        } catch {
            savedLine = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
        }
        saving = false
    }
}

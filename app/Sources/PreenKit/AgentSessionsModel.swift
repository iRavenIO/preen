import Foundation
import Observation

/// The time filter of Sessions.
public enum AgentTimeFilter: String, CaseIterable, Sendable, Identifiable {
    case hour, today, week, month, all
    public var id: String { rawValue }
}

/// The small picture of a row: four lanes of 40 digits, 0 to 9.
public struct AgentSessionShape: Equatable, Sendable {
    public var model, commands, files, look: [Int]

    init(_ s: AgentLogShape) {
        func digits(_ t: String) -> [Int] { t.prefix(40).map { $0.wholeNumberValue ?? 0 } }
        model = digits(s.model); commands = digits(s.commands); files = digits(s.files); look = digits(s.look)
    }
}

/// One row of Sessions. Every text is safe to draw except `projectPath`, which is the filter's value: draw it
/// through `AgentLogText.line`.
public struct AgentSessionRow: Equatable, Sendable, Identifiable {
    public var id: String
    /// What opens the session's page.
    public var ref: AgentLogSessionRef
    public var title, agent, project, projectPath: String
    public var start, last: Date?
    public var working, paused: Bool
    /// "Working now", "Paused" or "Ended".
    public var state: String
    /// `cost` is empty when no call has a price; `tokens` says when they are not recorded.
    public var duration, actions, tokens, cost: String
    /// "2 need a look", empty when none does.
    public var look: String
    public var high, failed, helpers: Int
    public var shape: AgentSessionShape
    /// Its network is cut now.
    public var cut = false
}

public enum AgentSessionsState: Equatable, Sendable {
    case logOff, loading, rows, empty, nothingForFilter
    /// With a button "Try Again" (`retry()`).
    case failed(String)
}

/// The page Sessions: the runs with filters, by page, refreshed from the watch.
@MainActor @Observable
public final class AgentSessionsModel: AgentLogListener {
    static let pageSize = 50
    static let refreshEvery: TimeInterval = 2
    static let typingPause: Duration = .milliseconds(250)
    /// A filter that is set and not yet read; the rows are still those of the one before.
    @ObservationIgnored private var stale = false

    public private(set) var rows: [AgentSessionRow] = []
    public private(set) var text = ""
    public private(set) var time = AgentTimeFilter.all
    /// Empty for every agent or project.
    public private(set) var agent = ""
    public private(set) var project = ""
    public private(set) var needsLook = false
    /// Why the last read did not work; rows already shown stay.
    public private(set) var failure: String?
    public private(set) var loadingMore = false
    public private(set) var pricesReadOn = ""
    /// The projects seen in the rows so far, for the filter's menu.
    public private(set) var projects: [String] = []

    private var loaded = false
    private var next = ""

    @ObservationIgnored private weak var log: AgentLogModel?
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let sleep: AgentLogSleep
    @ObservationIgnored private let calendar: Calendar
    @ObservationIgnored private let tasks = AgentLogTasks()
    @ObservationIgnored private let throttle: AgentLogThrottle
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var typed = 0
    @ObservationIgnored private var from: Date?
    @ObservationIgnored private var pages = 0
    @ObservationIgnored private var open = false

    init(log: AgentLogModel, client: any EngineService, now: @escaping @Sendable () -> Date,
         sleep: @escaping AgentLogSleep, calendar: Calendar = .current) {
        self.log = log; self.client = client; self.now = now; self.sleep = sleep; self.calendar = calendar
        throttle = AgentLogThrottle(seconds: Self.refreshEvery, now: now, sleep: sleep)
    }

    public var state: AgentSessionsState {
        if log?.state?.on == false { return .logOff }
        if !rows.isEmpty { return .rows }
        if let failure { return .failed(failure) }
        if let failure = log?.failure, log?.state == nil { return .failed(failure) }
        if !loaded { return .loading }
        return filtered ? .nothingForFilter : .empty
    }

    public var hasMore: Bool { !next.isEmpty }
    public var agents: [String] { log?.state?.readable ?? [] }
    public var filtered: Bool { !text.isEmpty || time != .all || !agent.isEmpty || !project.isEmpty || needsLook }

    // MARK: The page

    public func appeared() async {
        open = true
        log?.listen(self)
        await reload(clear: stale)
    }

    public func disappeared() {
        open = false
        log?.unlisten(self)
        generation += 1
        typed += 1
        loadingMore = false
        throttle.cancel()
        tasks.cancel()
    }

    public func retry() async {
        failure = nil
        if let log, log.state == nil { await log.load() }
        await reload(clear: stale)
    }

    // MARK: Filters

    /// Asks after a short pause, so that typing sends one request.
    public func setText(_ t: String) async {
        guard t != text else { return }
        text = t
        stale = true
        typed += 1
        let mine = typed
        // Answers for the old text are dropped from now on.
        generation += 1
        await tasks.run { [self] in
            do { try await sleep(Self.typingPause) } catch { return }
            guard mine == typed else { return }
            await reload(clear: true)
        }
    }

    public func setTime(_ t: AgentTimeFilter) async {
        guard t != time else { return }
        time = t
        await reload(clear: true)
    }

    public func setAgent(_ a: String) async {
        guard a != agent else { return }
        agent = a
        await reload(clear: true)
    }

    public func setProject(_ p: String) async {
        guard p != project else { return }
        project = p
        await reload(clear: true)
    }

    public func setNeedsLook(_ on: Bool) async {
        guard on != needsLook else { return }
        needsLook = on
        await reload(clear: true)
    }

    /// From a card of Activity: this agent, no other filter.
    public func show(agent a: String) async {
        agent = a; text = ""; project = ""; time = .all; needsLook = false
        typed += 1
        await reload(clear: true)
    }

    // MARK: Reading

    private var filter: AgentLogFilter {
        var f = AgentLogFilter()
        f.text = String(text.trimmingCharacters(in: .whitespacesAndNewlines).prefix(200))
        f.agent = agent; f.project = project; f.needsLook = needsLook; f.from = from
        return f
    }

    private func start(of t: AgentTimeFilter) -> Date? {
        switch t {
        case .hour: now().addingTimeInterval(-3600)
        case .today: calendar.startOfDay(for: now())
        case .week: now().addingTimeInterval(-7 * 86_400)
        case .month: now().addingTimeInterval(-30 * 86_400)
        case .all: nil
        }
    }

    private func reload(clear: Bool) async {
        generation += 1
        loadingMore = false
        if clear { rows = []; next = ""; loaded = false; pages = 0; failure = nil; stale = false }
        await tasks.run { [self] in
            if let log, log.state == nil { await log.load() }
            guard log?.isOn == true else { return }
            await readFirst()
        }
    }

    private func readFirst() async {
        let g = generation
        from = start(of: time)
        do {
            let answer = try await client.agentlogRuns(filter, limit: Self.pageSize, page: "")
            guard g == generation else { return }
            take(answer)
        } catch {
            guard g == generation, !Task.isCancelled else { return }
            failure = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
        }
    }

    /// The newest page over what is shown: a row keeps its id, and older pages stay.
    private func take(_ answer: AgentLogSessions) {
        let fresh = answer.sessions.map(row)
        failure = nil
        pricesReadOn = answer.pricesReadOn
        loaded = true
        if pages <= 1 || answer.next.isEmpty {
            rows = fresh
            next = answer.next
            pages = 1
        } else {
            let ids = Set(fresh.map(\.id))
            rows = fresh + rows.filter { !ids.contains($0.id) }
        }
        noteProjects()
    }

    public func loadMore() async {
        guard !next.isEmpty, !loadingMore else { return }
        loadingMore = true
        let g = generation
        await tasks.run { [self] in
            do {
                let answer = try await client.agentlogRuns(filter, limit: Self.pageSize, page: next)
                guard g == generation else { return }
                let ids = Set(rows.map(\.id))
                rows += answer.sessions.map(row).filter { !ids.contains($0.id) }
                next = answer.next
                pages += 1
                failure = nil
                noteProjects()
            } catch {
                guard g == generation, !Task.isCancelled else { return }
                failure = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
            }
        }
        if g == generation { loadingMore = false }
    }

    private func noteProjects() {
        let all = Set(projects).union(rows.map(\.projectPath).filter { !$0.isEmpty })
        projects = all.sorted()
    }

    private func row(_ s: AgentLogSession) -> AgentSessionRow {
        let working = s.state == "working"
        let name = s.project.isEmpty ? "" : AgentLogText.line((s.project as NSString).lastPathComponent)
        var title = AgentLogText.line(s.title)
        // With "Actions only" no request is kept.
        if title.isEmpty {
            title = [name, s.first.map { AgentLogText.clock($0, date: true, timeZone: calendar.timeZone) } ?? ""]
                .filter { !$0.isEmpty }.joined(separator: ", ")
        }
        let t = s.tokens
        let seconds = s.first.flatMap { a in s.last.map { $0.timeIntervalSince(a) } } ?? 0
        return AgentSessionRow(
            id: s.agent + "\u{1f}" + s.session,
            ref: AgentLogSessionRef(agent: s.agent, session: s.session, parentSession: s.parentSession),
            title: title, agent: AgentLogText.line(s.agent), project: name, projectPath: s.project,
            start: s.first, last: s.last, working: working, paused: s.state == "paused",
            state: AgentLogText.state(working: working, paused: s.state == "paused"),
            duration: AgentLogText.duration(seconds), actions: AgentLogText.actions(s.kinds.values.reduce(0, +)),
            tokens: t.recorded ? AgentLogText.tokens(t.total) : AgentLogText.notRecorded,
            cost: t.recorded && t.calls > t.unpriced ? AgentLogText.cost(t.cost) : "",
            look: s.marked > 0 ? AgentLogText.needLook(s.marked) : "", high: s.high, failed: s.failed,
            helpers: s.helpers, shape: AgentSessionShape(s.shape))
    }

    // MARK: The watch

    public func logChanged(_ changes: AgentLogChanges?) {
        guard open else { return }
        throttle.fire { [weak self] in
            guard let self, self.open, self.log?.isOn == true else { return }
            await self.tasks.run { await self.readFirst() }
        }
    }

    public func heldChanged() { logChanged(nil) }

    public func logCleared() {
        generation += 1
        rows = []; next = ""; pages = 0; projects = []; loaded = true; loadingMore = false; failure = nil
    }

    public func logSwitched() {
        guard open, log?.isOn == true else { return }
        Task { await reload(clear: true) }
    }
}

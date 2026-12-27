import Foundation
import Observation

/// Where the page of one session is.
public enum AgentSessionPhase: Equatable, Sendable {
    case none, loading, ready, logOff
    /// The log was cleared, or the session is not in it any more.
    case cleared, gone
    /// With a button "Try Again" (`retry()`).
    case failed(String)
}

public enum AgentStepsState: Equatable, Sendable {
    case loading, rows, empty, nothingForFilter
    case failed(String)
}

/// The pages of one session.
public enum AgentSessionTab: String, CaseIterable, Sendable {
    case timeline, tokens, files, programs
}

/// The filters of the list of steps.
public struct AgentStepFilter: Equatable, Sendable {
    public var text = ""
    public var inOutputs = false
    /// Empty for every kind; the engine's words.
    public var kinds: Set<String> = []
    public var failedOnly = false
    public var needsLook = false
    public var helpers = true
    /// One file of the Files page.
    public var path = ""

    public init() {}

    /// Helpers count as part of the session, so leaving them out is a filter too.
    public var isSet: Bool {
        !text.isEmpty || !kinds.isEmpty || failedOnly || needsLook || !helpers || !path.isEmpty
    }
}

public struct AgentFigure: Equatable, Sendable, Identifiable {
    public var id: String { title }
    public var title, value: String
}

/// What stays above the pages of a session.
public struct AgentSessionHead: Equatable, Sendable {
    public var title, agent, project, projectPath: String
    public var working: Bool
    public var state: String
    /// The engine's word for the state, and what it says about Pause.
    public var paused = false
    public var control: AgentLogCanControl?
    public var start: Date?
    /// Duration, Requests, Model calls, Actions, Failed, Tokens, At API prices, Need a look. Of the span when one
    /// is chosen.
    public var figures: [AgentFigure]
    public var helpersCut: Bool
}

/// The head of a group of steps: one request.
public struct AgentStepGroup: Equatable, Sendable, Identifiable {
    /// The request's id; empty for what came before the first.
    public var id: String
    public var title, duration, actions, tokens: String
    /// Newest first. `row(_:)` gives each.
    public var rowIDs: [String]
}

public struct AgentStepLine: Equatable, Sendable, Identifiable {
    public var id: String
    public var time: Date?
    /// "You", "Command", "Read" and so on; `rawKind` is the engine's word.
    public var kind, rawKind: String
    /// Nil while the text is not held: `rowAppeared(_:)` asks for it again.
    public var text: String?
    /// The duration, "Failed" or "Running".
    public var trailing: String
    public var failed, high, helper: Bool
    /// The reasons of the rules, empty when none marked it.
    public var reason: String
}

/// The page of one session: head, lanes, steps and the chosen step. One model serves every session: `open` takes
/// another one, and what is still under way for the old one is dropped.
@MainActor @Observable
public final class AgentSessionModel: AgentLogListener, AgentStepDetails {
    static let pageSize = 200
    /// The most rows whose text is held.
    static let textLimit = 1000
    /// The most pages one refresh or one refill walks.
    static let walk = 5
    static let refreshEvery: TimeInterval = 1
    static let typingPause: Duration = .milliseconds(250)
    /// A filter that is set and not yet read; the steps are still those of the one before.
    @ObservationIgnored private var stale = false

    public private(set) var ref: AgentLogSessionRef?
    public private(set) var info: AgentLogSessionInfo?
    public private(set) var layout = LaneLayout.empty
    public private(set) var viewport = LaneViewport()
    public private(set) var axis = LaneAxis.time
    public private(set) var span: AgentLogSpan?
    public private(set) var filter = AgentStepFilter()
    public private(set) var groups: [AgentStepGroup] = []
    public private(set) var selectedID: String?
    public private(set) var detail: AgentLogStepDetail?
    public private(set) var detailFailure: String?
    /// The text search ran out of time.
    public private(set) var searchCut = false
    public private(set) var loadingOlder = false
    /// Kept while the session stays open.
    public private(set) var tab = AgentSessionTab.timeline
    public let tokensPage: AgentTokensModel
    public let filesPage: AgentFilesModel
    public let programsPage: AgentProgramsModel

    /// The step "Show in Timeline" asked for, until the page of its session takes it.
    @ObservationIgnored private var wanted: (ref: AgentLogSessionRef, id: String, time: Date?)?
    /// Counts the calls of `want`, so that a page already open for that session takes the step.
    public private(set) var wants = 0
    private var cleared = false
    /// What the last read without a span said.
    private var sessionRecorded = false
    private var gone = false
    private var failure: String?
    private var stepsFailure: String?
    private var stepsLoaded = false
    /// New steps held back while the list is scrolled.
    private var pending: [AgentLogStepRow] = []
    /// More came than one refresh reads.
    private var behind = false
    private var steps: [String: AgentLogStepRow] = [:]
    private var held: Set<String> = []
    /// One per page read, newest first, with the token that asked for it.
    private var chunks: [Chunk] = []
    private var older = ""

    private struct Chunk: Equatable {
        var token: String
        var ids: [String]
    }

    @ObservationIgnored private weak var log: AgentLogModel?
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let sleep: AgentLogSleep
    @ObservationIgnored private let tasks = AgentLogTasks()
    @ObservationIgnored private let throttle: AgentLogThrottle
    /// Counts the sessions opened; an answer for an older one is dropped.
    @ObservationIgnored private var run = 0
    /// Counts the filters and spans chosen; an answer of the list or the figures for an older one is dropped.
    @ObservationIgnored private var query = 0
    @ObservationIgnored private var typed = 0
    @ObservationIgnored private var picked = 0
    @ObservationIgnored private var refilling: Set<String> = []
    @ObservationIgnored private var helperSessions: Set<String> = []
    @ObservationIgnored private var open = false
    @ObservationIgnored private var atTop = true

    init(log: AgentLogModel, client: any EngineService, home: String = NSHomeDirectory(),
         now: @escaping @Sendable () -> Date, sleep: @escaping AgentLogSleep) {
        self.log = log; self.client = client; self.now = now; self.sleep = sleep
        hold = log.hold
        tokensPage = AgentTokensModel(client: client, now: now, sleep: sleep)
        filesPage = AgentFilesModel(client: client, home: home, now: now, sleep: sleep)
        programsPage = AgentProgramsModel(client: client, now: now, sleep: sleep)
        throttle = AgentLogThrottle(seconds: Self.refreshEvery, now: now, sleep: sleep)
    }

    /// Holding the files of this session.
    public var cutNote: String { AgentControlText.cutNote(monitor: log?.watchMonitor ?? "") }
    public let hold: AgentHoldModel

    // MARK: States

    public var phase: AgentSessionPhase {
        if log?.state?.on == false { return .logOff }
        if cleared { return .cleared }
        if gone { return .gone }
        guard ref != nil else { return .none }
        if info != nil { return .ready }
        if let failure { return .failed(failure) }
        return .loading
    }

    public var stepsState: AgentStepsState {
        if !groups.isEmpty { return .rows }
        if let stepsFailure { return .failed(stepsFailure) }
        if !stepsLoaded { return .loading }
        return filter.isSet || span != nil ? .nothingForFilter : .empty
    }

    /// Why a later read did not work while the page shows what it had.
    public var line: String? { info != nil ? failure ?? (groups.isEmpty ? nil : stepsFailure) : nil }
    public var hasOlder: Bool { !older.isEmpty }
    /// "4 new steps" while the list is not at the top.
    public var pill: String? {
        behind ? AgentLogText.manyNewSteps : pending.isEmpty ? nil : AgentLogText.newSteps(pending.count)
    }
    /// The line of a chosen span; `showAll()` takes it away.
    public func spanLine(timeZone: TimeZone = .current) -> String? {
        span.map { AgentLogText.span($0, timeZone: timeZone) }
    }
    /// "3 without a time".
    public var unplacedLine: String? { layout.unplaced > 0 ? AgentLogText.withoutTime(layout.unplaced) : nil }
    /// The ids in the list, newest first.
    public var rowIDs: [String] { chunks.flatMap(\.ids) }
    /// How many rows hold their text.
    var heldTexts: Int { held.count + pending.count }

    // MARK: The page

    /// Shows a session, from its start.
    public func open(_ new: AgentLogSessionRef) async {
        close()
        reset()
        ref = new
        open = true
        log?.warnings?.sessionOpened(agent: new.agent, session: new.parentSession.isEmpty ? new.session : new.parentSession)
        log?.listen(self)
        await readAll()
    }

    /// The page is shown again: what was read stays and is read anew.
    public func appeared() async {
        guard ref != nil, !open else { return }
        open = true
        log?.listen(self)
        await refresh()
    }

    public func disappeared() {
        open = false
        log?.unlisten(self)
        close()
    }

    public func retry() async {
        failure = nil; stepsFailure = nil
        if let log, log.state == nil { await log.load() }
        if info == nil { await readAll() } else { await refresh() }
    }

    private func close() {
        run += 1; query += 1; typed += 1; picked += 1
        loadingOlder = false
        refilling = []
        throttle.cancel()
        tasks.cancel()
        tokensPage.load.cancel()
        filesPage.load.cancel()
        programsPage.cancel()
    }

    private func reset() {
        info = nil; layout = .empty; viewport = LaneViewport(); span = nil; filter = AgentStepFilter()
        cleared = false; gone = false; failure = nil; helperSessions = []; sessionRecorded = false
        tab = .timeline
        tokensPage.reset()
        filesPage.reset()
        programsPage.reset()
        clearSteps()
        closeDetail()
    }

    private func clearSteps() {
        chunks = []; steps = [:]; held = []; pending = []; behind = false; older = ""; groups = []
        stepsLoaded = false; stepsFailure = nil; searchCut = false; loadingOlder = false
        stale = false
        atTop = true
    }

    private func readAll() async {
        let r = run
        await tasks.run { [self] in
            if let log, log.state == nil { await log.load() }
            guard r == run, log?.isOn == true else { return }
            await readInfo()
            guard r == run, !gone else { return }
            await readLanes()
            guard r == run, !gone else { return }
            await readFirstSteps()
        }
    }

    /// True when the answer says the session is not there, which ends the page quietly.
    private func failed(_ error: Error) -> String? {
        let (code, message) = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer)
        if code == "bad-request", message == "the session is not in the log" {
            info = nil; layout = .empty; gone = true
            tokensPage.reset(); filesPage.reset(); programsPage.reset()
            clearSteps(); closeDetail()
            return nil
        }
        return message
    }

    private func readInfo() async {
        guard let ref else { return }
        let r = run, asked = span
        do {
            let answer = try await client.agentlogSession(agent: ref.agent, session: ref.session, span: asked)
            guard r == run, asked == span else { return }
            info = answer; failure = nil; gone = false
            if asked == nil { sessionRecorded = answer.figures.tokens.recorded }
            regroup()
        } catch {
            guard r == run, !Task.isCancelled else { return }
            failure = failed(error)
        }
    }

    private func readLanes() async {
        guard let ref else { return }
        let r = run
        do {
            let answer = try await client.agentlogLanes(agent: ref.agent, session: ref.session, span: nil)
            guard r == run else { return }
            let marks = LaneMark.all(answer.lanes)
            helperSessions.formUnion(marks.filter { $0.lane == .helpers }.map(\.id))
            place(marks)
        } catch {
            guard r == run, !Task.isCancelled else { return }
            failure = failed(error)
        }
    }

    // MARK: Pages

    public func show(_ page: AgentSessionTab) { tab = page }

    /// The page Tokens came into view; what it shows is read when it is missing or old.
    public func tokensSeen() { if let ref { tokensPage.load.seen(ref, span) } }
    public func filesSeen() { if let ref { filesPage.load.seen(ref, span) } }

    public func programsSeen() {
        guard let ref else { return }
        programsPage.working = { [weak self] in self?.info?.state == "working" }
        programsPage.monitorLost = { [weak self] in self?.log?.watchMonitor == "lost" }
        programsPage.seen(ref, span)
    }

    /// Only one of these pages can be seen at a time.
    public func tokensHidden() { tokensPage.load.hide() }
    public func filesHidden() { filesPage.load.hide() }
    public func programsHidden() { programsPage.hide() }

    /// From a program to the step that explains it. No filter or span may hide it.
    public func showInTimeline(step id: String, at time: Date?) async -> String? {
        tab = .timeline
        let r = run
        await setFilter(AgentStepFilter())
        await showAll()
        guard r == run else { return nil }
        return await reveal(step: id, at: time)
    }

    /// A click on a file: the Timeline, with the steps of that file only. The counts of the file include the
    /// helpers, so the list does too.
    public func showFile(_ line: AgentFileLine) async {
        // A file that only the monitor knows has no action in the log to show.
        guard line.kind == .file, line.note.isEmpty else { return }
        var f = filter
        f.path = Self.filterPath(project: info?.project ?? "", path: line.path, outside: line.outside)
        f.helpers = true
        tab = .timeline
        await setFilter(f)
    }

    /// The path a file of the Files page is asked for in the list of steps.
    public static func filterPath(project: String, path: String, outside: Bool) -> String {
        outside || project.isEmpty ? path : (project.hasSuffix("/") ? project : project + "/") + path
    }

    /// The first mark of a helper in the lanes, when there is one to go to.
    public func markIndex(helper session: String) -> Int? {
        layout.marks.firstIndex { $0.lane == .helpers && $0.id == session }
    }

    // MARK: Lanes

    private func place(_ marks: [LaneMark]) {
        let next = LaneLayout(marks: marks, axis: axis, now: now())
        viewport.carry(from: layout, to: next)
        layout = next
    }

    public func setAxis(_ a: LaneAxis) {
        guard a != axis else { return }
        axis = a
        place(layout.marks)
    }

    /// Lets the open marks grow. A view that reduces motion does not call it.
    public func tick() {
        if layout.hasOpen, info?.state == "working" { place(layout.marks) }
    }

    public func zoom(by factor: Double, at u: Double = 0.5) { viewport.zoom(by: factor, at: u) }
    public func pan(by u: Double) { viewport.pan(by: u) }
    public func fit() { viewport.fit() }
    /// Brings a mark chosen with the keyboard into view.
    public func show(mark index: Int) {
        if let m = layout.placed(index) { viewport.show(m.x) }
    }

    /// The words of a mark for VoiceOver.
    public func words(mark index: Int) -> String {
        guard layout.marks.indices.contains(index) else { return "" }
        let m = layout.marks[index]
        let text = held.contains(m.id) ? steps[m.id]?.line ?? "" : ""
        return AgentLogText.markWords(m, text: text, seconds: layout.seconds(index, now: now()))
    }

    // MARK: Span and filters

    /// A drag over the lanes, as parts of what is shown.
    public func drag(from a: Double, to b: Double) async {
        guard let s = layout.span(from: viewport.window.part(at: a), to: viewport.window.part(at: b)) else { return }
        await choose(s)
    }

    public func selectRequest(_ id: String) async {
        guard let q = info?.requests.first(where: { $0.id == id }), let start = q.start else { return }
        // `to` is not included, so the last step of the request needs a moment more.
        await choose(AgentLogSpan(start, (q.end ?? now()).addingTimeInterval(0.001)))
    }

    public func showAll() async {
        guard span != nil else { return }
        await choose(nil)
    }

    private func choose(_ s: AgentLogSpan?) async {
        span = s
        query += 1
        clearSteps()
        tokensPage.load.spanChanged(s)
        filesPage.load.spanChanged(s)
        programsPage.load.spanChanged(s)
        let r = run
        await tasks.run { [self] in
            await readInfo()
            guard r == run, !gone else { return }
            await readFirstSteps()
        }
    }

    public func setFilter(_ f: AgentStepFilter) async {
        guard f != filter else { return }
        let onlyText = f.text != filter.text
        filter = f
        stale = true
        query += 1
        typed += 1
        let mine = typed, r = run
        await tasks.run { [self] in
            if onlyText {
                do { try await sleep(Self.typingPause) } catch { return }
            }
            guard mine == typed, r == run else { return }
            clearSteps()
            await readFirstSteps()
        }
    }

    // MARK: Steps

    private func stepQuery(_ page: String) -> AgentLogStepQuery {
        var q = AgentLogStepQuery()
        q.limit = Self.pageSize
        q.page = page
        q.text = String(filter.text.prefix(200))
        q.inOutput = filter.inOutputs && !filter.text.isEmpty
        q.kinds = filter.kinds.sorted()
        q.failed = filter.failedOnly; q.look = filter.needsLook; q.helpers = filter.helpers; q.path = filter.path
        q.span = span
        return q
    }

    /// One page, or nil when it is for another session or filter by now, or did not work.
    private func readPage(_ token: String) async -> AgentLogSteps? {
        guard let ref else { return nil }
        let r = run, q = query
        do {
            let answer = try await client.agentlogSteps(agent: ref.agent, session: ref.session, query: stepQuery(token))
            guard r == run, q == query else { return nil }
            stepsFailure = nil
            helperSessions.formUnion(answer.steps.map(\.session).filter { !$0.isEmpty })
            if answer.cut { searchCut = true }
            return answer
        } catch {
            guard r == run, q == query, !Task.isCancelled else { return nil }
            stepsFailure = failed(error)
            return nil
        }
    }

    private func readFirstSteps() async {
        guard let page = await readPage("") else { return }
        clearSteps()
        stepsLoaded = true
        older = page.next
        searchCut = page.cut
        append(page.steps, token: "")
    }

    private func append(_ rows: [AgentLogStepRow], token: String) {
        let new = rows.filter { steps[$0.id] == nil }
        for s in new { steps[s.id] = s; held.insert(s.id) }
        chunks.append(Chunk(token: token, ids: new.map(\.id)))
        trim(around: chunks.count - 1)
        regroup()
    }

    public func loadOlder() async {
        guard !older.isEmpty, !loadingOlder else { return }
        loadingOlder = true
        let r = run, q = query, token = older
        await tasks.run { [self] in
            guard let page = await readPage(token) else { return }
            older = page.next
            append(page.steps, token: token)
        }
        if r == run, q == query { loadingOlder = false }
    }

    /// Drops the texts of the pages furthest from the one in use.
    private func trim(around at: Int) {
        guard held.count > Self.textLimit else { return }
        let far = chunks.indices.sorted { abs($0 - at) != abs($1 - at) ? abs($0 - at) > abs($1 - at) : $0 > $1 }
        for i in far where held.count > Self.textLimit && i != at {
            for id in chunks[i].ids where held.remove(id) != nil { steps[id]?.line = "" }
        }
    }

    /// A row came into view: its text is read again when it was dropped, and older steps near the end.
    public func rowAppeared(_ id: String) async {
        guard let k = chunks.firstIndex(where: { $0.ids.contains(id) }) else { return }
        if !held.contains(id) { await refill(k) }
        if !older.isEmpty, chunks.last?.ids.suffix(20).contains(id) == true { await loadOlder() }
    }

    private func refill(_ k: Int) async {
        let chunk = chunks[k]
        guard let mark = chunk.ids.first, !refilling.contains(mark) else { return }
        refilling.insert(mark)
        let r = run, q = query
        await tasks.run { [self] in
            var missing = Set(chunk.ids.filter { !held.contains($0) })
            var token = chunk.token
            // New steps can have moved the page, so it walks on until it has them all.
            for _ in 0..<Self.walk where !missing.isEmpty {
                guard let page = await readPage(token) else { return }
                for s in page.steps where missing.remove(s.id) != nil { steps[s.id] = s; held.insert(s.id) }
                if page.next.isEmpty { break }
                token = page.next
            }
            // One that did not come back stays without text, and is not asked again and again.
            held.formUnion(missing)
            if let now = chunks.firstIndex(where: { $0.ids.first == mark }) { trim(around: now) }
        }
        if r == run, q == query { refilling.remove(mark) }
    }

    public func row(_ id: String) -> AgentStepLine? {
        guard let s = steps[id] else { return nil }
        let failed = s.result == "failed"
        let trailing: String
        if failed {
            trailing = "Failed"
        } else if s.result == "open" {
            trailing = "Running"
        } else if let a = s.time, let b = s.end, b >= a {
            trailing = AgentLogText.duration(b.timeIntervalSince(a))
        } else {
            trailing = ""
        }
        return AgentStepLine(
            id: s.id, time: s.time, kind: AgentLogText.stepKind(s.kind), rawKind: s.kind,
            text: held.contains(s.id) ? AgentLogText.line(s.line) : nil, trailing: trailing, failed: failed,
            high: s.look.contains { $0.high }, helper: !s.session.isEmpty,
            reason: AgentLogText.line(s.look.map(\.why).filter { !$0.isEmpty }.joined(separator: ". ")))
    }

    private func regroup() {
        let requests = Dictionary((info?.requests ?? []).map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        var order: [String] = []
        var members: [String: [String]] = [:]
        for chunk in chunks {
            for id in chunk.ids {
                let g = steps[id]?.group ?? ""
                if members[g] == nil { order.append(g) }
                members[g, default: []].append(id)
            }
        }
        let time = now()
        groups = order.map { g in
            let q = requests[g]
            var duration = ""
            if let a = q?.start, let b = q?.end ?? (info?.state == "working" ? time : nil) {
                duration = AgentLogText.duration(b.timeIntervalSince(a))
            }
            let title = g.isEmpty ? AgentLogText.beforeFirst : AgentLogText.line(q?.text ?? "")
            return AgentStepGroup(
                id: g, title: title, duration: duration,
                actions: q.map { AgentLogText.actions($0.actions) } ?? "",
                tokens: q.map { $0.tokens.recorded ? AgentLogText.tokens($0.tokens.total) : "" } ?? "",
                rowIDs: members[g] ?? [])
        }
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
            await tasks.run { [self] in await readFirstSteps() }
        } else if !pending.isEmpty {
            let rows = pending
            pending = []
            prepend(rows)
        }
    }

    private func prepend(_ rows: [AgentLogStepRow]) {
        for s in rows { steps[s.id] = s; held.insert(s.id) }
        if let head = chunks.first, head.token.isEmpty, head.ids.count + rows.count <= Self.pageSize {
            chunks[0].ids = rows.map(\.id) + head.ids
        } else {
            chunks.insert(Chunk(token: "", ids: rows.map(\.id)), at: 0)
        }
        trim(around: 0)
        regroup()
    }

    /// The newest steps over what is shown: known ones change in place, new ones come in at the top, or wait
    /// behind the pill when the list is scrolled.
    private func readNewSteps() async {
        guard stepsLoaded else { return await readFirstSteps() }
        if behind { return }
        let r = run, q = query
        var token = "", top: [AgentLogStepRow] = [], middle: [(AgentLogStepRow, before: String)] = []
        var seen: Set<String> = [], met = false, more = ""
        let waiting = Set(pending.map(\.id))
        for _ in 0..<Self.walk {
            guard let page = await readPage(token) else { return }
            var fresh: [AgentLogStepRow] = []
            for s in page.steps {
                seen.insert(s.id)
                if steps[s.id] != nil {
                    if held.contains(s.id) { steps[s.id] = s } else { var t = s; t.line = ""; steps[s.id] = t }
                    if met { middle += fresh.map { ($0, before: s.id) } } else { top += fresh }
                    fresh = []
                    met = true
                } else if let i = pending.firstIndex(where: { $0.id == s.id }) {
                    pending[i] = s
                    top += fresh
                    fresh = []
                } else {
                    fresh.append(s)
                }
            }
            if !met { top += fresh }
            more = page.next
            if met || more.isEmpty || !waiting.isDisjoint(with: seen) { break }
            token = more
        }
        guard r == run, q == query else { return }
        if !met, !chunks.allSatisfy(\.ids.isEmpty), !more.isEmpty, waiting.isDisjoint(with: seen) {
            if atTop { await readFirstSteps() } else { behind = true }
            return
        }
        for (s, before) in middle {
            guard let k = chunks.firstIndex(where: { $0.ids.contains(before) }),
                  let i = chunks[k].ids.firstIndex(of: before) else { continue }
            steps[s.id] = s; held.insert(s.id)
            chunks[k].ids.insert(s.id, at: i)
        }
        if atTop {
            let rows = top + pending
            pending = []
            if rows.isEmpty { regroup() } else { prepend(rows) }
        } else {
            pending = top + pending
            if pending.count > Self.textLimit { pending = []; behind = true }
            regroup()
        }
        // An open step further down can have ended; its page is read again, two at most.
        let openPages = chunks.indices.filter { k in
            chunks[k].ids.contains { steps[$0]?.result == "open" && !seen.contains($0) && held.contains($0) }
        }
        for k in openPages.prefix(2) where k < chunks.count {
            guard let page = await readPage(chunks[k].token) else { return }
            for s in page.steps where held.contains(s.id) { steps[s.id] = s }
        }
    }

    // MARK: The chosen step

    public func select(_ id: String) async {
        guard let ref, !id.isEmpty else { return }
        picked += 1
        let mine = picked, r = run
        if selectedID != id { detail = nil }
        selectedID = id
        detailFailure = nil
        await tasks.run { [self] in
            do {
                let answer = try await client.agentlogStep(agent: ref.agent, session: ref.session, id: id)
                guard r == run, mine == picked else { return }
                detail = answer
            } catch {
                guard r == run, mine == picked, !Task.isCancelled else { return }
                detailFailure = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
            }
        }
    }

    public var hasPreviousStep: Bool { detail?.previous.isEmpty == false }
    public var hasNextStep: Bool { detail?.next.isEmpty == false }

    /// The older step.
    public func selectPrevious() async {
        if let id = detail?.previous, !id.isEmpty { await select(id) }
    }

    /// The newer step.
    public func selectNext() async {
        if let id = detail?.next, !id.isEmpty { await select(id) }
    }

    public func closeDetail() {
        picked += 1
        selectedID = nil; detail = nil; detailFailure = nil
    }

    /// A click on a mark: the row it stands for, with older steps read until it is there. Nil when the filters
    /// leave it out.
    public func reveal(mark index: Int) async -> String? {
        guard layout.marks.indices.contains(index) else { return nil }
        let m = layout.marks[index]
        return await reveal { [self] in
            switch m.lane {
            case .model:
                guard let at = m.end ?? m.start else { return nil }
                return rowIDs.first { steps[$0]?.time.map { $0 <= at } == true }
            case .helpers:
                return rowIDs.first { steps[$0]?.session == m.id }
            default:
                return steps[m.id] != nil ? m.id : nil
            }
        }
    }

    /// The row of one step, with older steps read until it is there. When the list cannot reach it, the span of
    /// five minutes around its time is chosen, which surely holds it.
    public func reveal(step id: String, at time: Date?) async -> String? {
        let find: () -> String? = { [self] in steps[id] != nil ? id : nil }
        let r = run
        if let found = await reveal(find) { return found }
        guard r == run, let time, !gone else { return nil }
        await choose(AgentLogSpan(time.addingTimeInterval(-150), time.addingTimeInterval(150)))
        guard r == run else { return nil }
        return await reveal(find)
    }

    private func reveal(_ find: () -> String?) async -> String? {
        let r = run, q = query
        if !pending.isEmpty || behind { await showNew() }
        while find() == nil, !older.isEmpty, r == run, q == query {
            let before = older
            await loadOlder()
            if older == before { break }
        }
        guard r == run, q == query else { return nil }
        return find()
    }

    /// From the Log: the page of this session opens anew and goes to the step.
    public func want(_ ref: AgentLogSessionRef, step id: String, at time: Date?) {
        wanted = (ref, id, time)
        wants += 1
    }

    public func takeWanted(_ ref: AgentLogSessionRef) -> (id: String, time: Date?)? {
        guard let w = wanted, w.ref == ref else { return nil }
        wanted = nil
        return (w.id, w.time)
    }

    // MARK: Head and tokens

    public var head: AgentSessionHead? {
        guard let info else { return nil }
        let working = info.state == "working"
        let f = info.figures, t = f.tokens
        let requests = info.requests.filter { q in
            guard !q.id.isEmpty else { return false }
            guard let span else { return true }
            guard let a = q.start else { return false }
            // A request ends where the next starts, so ending at the span's start is not inside it.
            return a < span.to && (a >= span.from || (q.end ?? .distantFuture) > span.from)
        }.count
        let name = info.project.isEmpty ? "" : AgentLogText.line((info.project as NSString).lastPathComponent)
        var title = AgentLogText.line(info.title)
        if title.isEmpty {
            title = [name, info.first.map { AgentLogText.clock($0, date: true) } ?? ""]
                .filter { !$0.isEmpty }.joined(separator: ", ")
        }
        let seconds = Double(f.durationMS) / 1000
        return AgentSessionHead(
            title: title, agent: AgentLogText.line(info.agent), project: name,
            projectPath: AgentLogText.line(info.project, limit: 1024), working: working,
            state: AgentLogText.state(working: working, paused: info.state == "paused"),
            paused: info.state == "paused", control: info.control, start: info.first,
            figures: [
                AgentFigure(title: "Duration", value: AgentLogText.duration(seconds)),
                AgentFigure(title: "Requests", value: "\(requests)"),
                AgentFigure(title: "Model calls", value: t.recorded ? "\(t.calls)" : AgentLogText.notRecorded),
                AgentFigure(title: "Actions", value: "\(f.actions)"),
                AgentFigure(title: "Failed", value: "\(f.results["failed"] ?? 0)"),
                AgentFigure(title: "Tokens", value: t.recorded ? AgentLogText.tokens(t.total) : AgentLogText.notRecorded),
                AgentFigure(title: "At API prices", value: priced(t)),
                AgentFigure(title: "Need a look", value: "\(f.marked)"),
            ],
            helpersCut: info.helpersCut)
    }

    private func priced(_ t: AgentLogTokens) -> String {
        guard t.recorded else { return AgentLogText.notRecorded }
        return t.calls > t.unpriced ? String(format: "$%.2f", t.cost) : "No price"
    }

    /// What the page Tokens shows of the figures; of the span when one is chosen.
    public var tokenReport: AgentTokenReport? {
        info.map { AgentTokenReport.make($0, span: span, now: now(), sessionRecorded: sessionRecorded) }
    }

    // MARK: The watch

    private func refresh() async {
        let r = run
        await tasks.run { [self] in
            guard log?.isOn == true, !cleared else { return }
            await readInfo()
            guard r == run, !gone else { return }
            tokensPage.load.grew()
            filesPage.load.grew()
            programsPage.load.grew()
            await readLanes()
            guard r == run, !gone else { return }
            let chosen = selectedID
            let wasOpen = detail?.result == "open"
            if stale { clearSteps() }
            await readNewSteps()
            if r == run, wasOpen, let chosen, chosen == selectedID { await select(chosen) }
        }
    }

    /// True when the session itself or one of its helpers changed.
    private func concerns(_ c: AgentLogChanges) -> Bool {
        guard let ref else { return false }
        func mine(_ agent: String, _ session: String, _ parent: String) -> Bool {
            agent == ref.agent && (session == ref.session || parent == ref.session
                || helperSessions.contains(session) || helperSessions.contains(parent))
        }
        return c.sessions.contains { mine($0.agent, $0.session, $0.parentSession) }
            || c.actions.contains { mine($0.agent, $0.session, $0.parentSession) }
    }

    public func logChanged(_ changes: AgentLogChanges?) {
        guard open, !cleared else { return }
        // It names no session, so the page asks for this one again.
        if changes?.programs == true { programsPage.load.grew() }
        guard changes.map(concerns) ?? true else { return }
        throttle.fire { [weak self] in
            guard let self, self.open else { return }
            await self.refresh()
        }
    }

    public func heldChanged() {
        guard open, !cleared else { return }
        Task { await refresh() }
    }

    public func logCleared() {
        close()
        info = nil; layout = .empty; span = nil
        tokensPage.reset(); filesPage.reset(); programsPage.reset()
        clearSteps()
        closeDetail()
        cleared = true
    }

    public func logSwitched() {
        guard open, log?.isOn == true, info == nil, !cleared else { return }
        Task { await readAll() }
    }
}

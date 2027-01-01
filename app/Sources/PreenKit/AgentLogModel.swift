import Foundation
import Observation

/// What a card of the Activity page shows. Every text is already safe to draw.
public struct AgentLogCard: Equatable, Sendable, Identifiable {
    public var name: String
    public var id: String { name }
    public var working, paused: Bool
    /// "Working now", "5 minutes ago", or the quiet line of an agent not used.
    public var when: String
    public var quiet: Bool
    /// The last folder of the project and its full path; empty when unknown.
    public var project, projectPath: String
    /// The last action: empty when there is none.
    public var symbol, kindWord, line: String
    public var today, marked, high: Int
    /// The agent's own error and what could not be read, in plain words; empty when all is well.
    public var problem: String
    /// The problem as a sentence of its own: its first letter is a capital.
    public var problemSentence: String { problem.prefix(1).uppercased() + problem.dropFirst() }
    /// The session of the last action, so that the card can open it; nil when the engine named none.
    public var session: AgentLogSessionRef?
    /// The network of one of its sessions is cut.
    public var cut = false
}

/// A page that shows something of the log. The one watch of `AgentLogModel` tells it what happened.
@MainActor
public protocol AgentLogListener: AnyObject {
    /// Something was written. Nil when the watch came (back), so anything can have changed.
    func logChanged(_ changes: AgentLogChanges?)
    func logCleared()
    /// The record was turned on or off.
    func logSwitched()
    /// What is paused changed, so the state of a session did.
    func heldChanged()
}

extension AgentLogListener {
    public func heldChanged() {}
}

/// The Activity page of the Agents section. One `agentlog_watch` serves the whole app: it starts when the record
/// is on or the page is opened, and runs until the engine ends. It keeps only what Activity needs.
@MainActor @Observable
public final class AgentLogModel {
    public enum Question: Equatable, Sendable { case clear, toActions }

    /// The setting and state, nil before the first answer.
    public private(set) var state: AgentLogState? {
        didSet {
            guard oldValue?.on != state?.on, oldValue != nil else { return }
            for l in listening { l.logSwitched() }
        }
    }
    public private(set) var activity: [AgentLogAgentActivity] = []
    /// The first read of a run of "on"; nil when none goes on.
    public private(set) var progress: AgentLogProgress?
    /// The watch's last word: "on", "off" or "busy", and the error of a pass.
    public private(set) var watchState = ""
    public private(set) var watchError = ""
    /// The watch's word on the monitor: "on", "off" or "lost".
    public private(set) var watchMonitor = ""
    /// Why the state could not be read.
    public private(set) var failure: String?
    /// The line of a request that did not work or was not approved.
    public private(set) var line: String?
    /// Set when the engine ended under the model.
    public private(set) var engineGone = false
    public private(set) var working = false
    public private(set) var question: Question?
    /// The choice of the start page.
    public var choice: AgentLogKeep = .everything
    /// Counts the batches of changes and the clears, for a page that lists actions.
    public private(set) var changeCount = 0
    public private(set) var resetCount = 0

    /// The seconds in which an action counts as going on.
    static let workingSeconds: TimeInterval = 120
    static let keptSeconds: TimeInterval = 30 * 86_400
    /// How long after a watch that failed the next one starts; the last one repeats.
    static let retryAfter = [5, 15, 60]
    /// The most seconds between two reads of the state while changes come in.
    static let stateEvery: TimeInterval = 10

    @ObservationIgnored let client: any EngineService
    @ObservationIgnored private let ownerCheck: any OwnerCheck
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private var watching: Task<Void, Never>?
    @ObservationIgnored private var stateReadAt = Date.distantPast
    /// Counts the changes this window asked for, so an older read never takes their answer back.
    @ObservationIgnored private var changes = 0

    @ObservationIgnored private let sleep: AgentLogSleep
    @ObservationIgnored private var retrying: Task<Void, Never>?
    @ObservationIgnored private let home: String
    @ObservationIgnored private var failures = 0
    @ObservationIgnored private var screenOpen = false
    @ObservationIgnored private var listeners: [ObjectIdentifier: Listener] = [:]

    private struct Listener { weak var value: (any AgentLogListener)? }

    /// The message about a dangerous action, which hears of opened sessions and of what is paused.
    @ObservationIgnored weak var warnings: AgentWarningModel?

    /// The pages Sessions, Timeline and Log. Each lives as long as this model, so its filters and place stay.
    @ObservationIgnored public private(set) lazy var sessions =
        AgentSessionsModel(log: self, client: client, now: now, sleep: sleep)
    @ObservationIgnored public private(set) lazy var session =
        AgentSessionModel(log: self, client: client, home: home, now: now, sleep: sleep)
    /// Pause, Continue and Stop: one for the window, so that an action goes on when its page is left.
    @ObservationIgnored public private(set) lazy var control =
        AgentControlModel(log: self, client: client)
    /// Holding the files of a session: one for the window, so that a move goes on when its sheet is left.
    @ObservationIgnored public private(set) lazy var hold =
        AgentHoldModel(log: self, client: client, home: home, now: now)
    /// Whether the page Activity is looked at, which the engine is told.
    @ObservationIgnored public private(set) lazy var looking =
        AgentLooking(send: { [client] in try await client.agentWatchLooking($0) }, sleep: sleep)
    /// The page Log.
    @ObservationIgnored public private(set) lazy var allActions =
        AgentAllLogModel(log: self, client: client, now: now, sleep: sleep)

    public init(client: any EngineService, ownerCheck: any OwnerCheck = NoOwnerCheck(),
                home: String = NSHomeDirectory(), now: @escaping @Sendable () -> Date = { Date() },
                sleep: @escaping AgentLogSleep = { try await Task.sleep(for: $0) }) {
        self.client = client; self.ownerCheck = ownerCheck; self.home = home; self.now = now; self.sleep = sleep
    }

    private var listening: [any AgentLogListener] { listeners.values.compactMap(\.value) }
    /// A page that needs the watch is open.
    private var needed: Bool { screenOpen || !listening.isEmpty }

    /// A page that opens: it hears of changes, and a watch that had failed starts at once.
    public func listen(_ page: any AgentLogListener) {
        listeners[ObjectIdentifier(page)] = Listener(value: page)
        if isOn { startWatch() }
    }

    public func unlisten(_ page: any AgentLogListener) {
        listeners[ObjectIdentifier(page)] = nil
        if !needed { retrying?.cancel(); retrying = nil }
    }

    public var isOn: Bool { state?.on == true }
    public var firstAnswerCame: Bool { state != nil || failure != nil || engineGone }
    public var watchStarted: Bool { watching != nil }

    // MARK: Reading

    /// Reads the state, and with the record on the activity, and starts the watch.
    public func load() async {
        await readState()
        guard isOn else { return }
        startWatch()
        await readActivity()
    }

    public func screenAppeared() async {
        screenOpen = true
        await load()
        if failure == nil, state != nil { startWatch() }
    }

    public func screenDisappeared() {
        screenOpen = false
        if !needed { retrying?.cancel(); retrying = nil }
    }

    private func readState() async {
        guard !engineGone else { return }
        let before = changes
        stateReadAt = now()
        do {
            let s = try await client.agentlogState()
            guard before == changes else { return }
            state = s; failure = nil
        } catch {
            if state == nil { failure = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1 }
        }
    }

    private func readStateNow() async {
        if now().timeIntervalSince(stateReadAt) >= Self.stateEvery { await readState() }
    }

    private func readActivity() async {
        guard !engineGone, let a = try? await client.agentlogActivity() else { return }
        activity = a.agents
    }

    // MARK: The watch

    /// Never two: the task is set before anything waits.
    private func startWatch() {
        guard watching == nil, !engineGone else { return }
        retrying?.cancel()
        retrying = nil
        watching = Task { [weak self, client] in
            do {
                let call = try await client.agentlogWatch()
                for try await event in call.events {
                    guard !Task.isCancelled else { return }
                    await self?.handle(event)
                }
            } catch {
                self?.watchFailed(error)
            }
            if !Task.isCancelled { self?.watchEnded() }
        }
    }

    private func watchEnded() {
        watching = nil
        watchState = ""; watchMonitor = ""
        retryLater()
    }

    private func retryLater() {
        guard retrying == nil, needed, !engineGone else { return }
        let wait = Self.retryAfter[min(failures, Self.retryAfter.count - 1)]
        failures += 1
        retrying = Task { [weak self, sleep] in
            do { try await sleep(.seconds(wait)) } catch { return }
            guard !Task.isCancelled, let self else { return }
            self.retrying = nil
            if self.needed { self.startWatch() }
        }
    }

    private func watchFailed(_ error: Error) {
        guard !Task.isCancelled, !engineGone else { return }
        watchError = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
        progress = nil
    }

    private func handle(_ event: EngineEvent) async {
        switch event {
        case .agentlogWatch(let w):
            // It works again: the next failure waits the shortest time.
            failures = 0
            if w.state != "off" { for l in listening { l.logChanged(nil) } }
            watchState = w.state; watchError = w.error; watchMonitor = w.monitor
            if w.state != "on" { progress = nil }
            await readState()
            if w.state != "off" { await readActivity() }
        case .agentlogProgress(let p):
            progress = p
        case .agentlogActivity(let a):
            activity = a.agents
            endProgress()
            await readStateNow()
        case .agentlogChanges(let c):
            failures = 0
            for l in listening { if c.reset { l.logCleared() } else { l.logChanged(c) } }
            changeCount += 1
            endProgress()
            if c.held { await control.readHeld(); warnings?.heldChanged() }
            // The pages read their session again: whether it can be cut is part of it.
            if c.cut { await control.readCuts(); tellHeld() }
            if c.reset { activity = []; resetCount += 1; await readState() } else { await readStateNow() }
        case .error(let e):
            watchFailed(EngineError.engine(code: e.code, message: e.message))
        default:
            break
        }
    }

    private func endProgress() {
        guard progress != nil else { return }
        progress = nil
        stateReadAt = .distantPast
    }

    public func engineDidExit() {
        stop()
        engineGone = true
        control.engineDidExit()
        hold.engineDidExit()
        progress = nil; question = nil; working = false; watchMonitor = ""
    }

    /// Ends the watch of this model; a restarted engine gets a new model.
    public func stop() {
        looking.stop()
        watching?.cancel()
        watching = nil
        retrying?.cancel()
        retrying = nil
    }

    // MARK: Changes

    public func turnOn() async { await set(on: true, keep: choice) }

    public func turnOff() async {
        await set(on: false, keep: AgentLogKeep(rawValue: state?.keep ?? "") ?? .everything)
    }

    /// Going to Actions only removes older days, so it is asked first.
    public func changeKeep(_ keep: AgentLogKeep) async {
        guard isOn, keep.rawValue != state?.keep else { return }
        if keep == .actions { line = nil; question = .toActions } else { await set(on: true, keep: keep) }
    }

    public func askClear() {
        guard !working else { return }
        line = nil
        question = .clear
    }

    public func cancelQuestion() { question = nil }

    public func confirmKeepChange() async {
        guard question == .toActions else { return }
        question = nil
        await set(on: true, keep: .actions)
    }

    /// One `agentlog_clear`, only after the confirmation and the check of the owner.
    public func confirmClear() async {
        guard question == .clear, !working else { return }
        question = nil
        working = true
        defer { working = false }
        if let refused = await ownerCheck.confirm(reason: AgentLogText.clearReason).line {
            line = refused
            return
        }
        do {
            let s = try await client.agentlogClear()
            changes += 1
            state = s
            activity = []
            resetCount += 1
            for l in listening { l.logCleared() }
        } catch {
            line = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
        }
    }

    private func set(on: Bool, keep: AgentLogKeep) async {
        guard !working, !engineGone else { return }
        working = true
        defer { working = false }
        line = nil
        do {
            let s = try await client.agentlogSet(on: on, keep: keep)
            changes += 1
            state = s
            if s.on {
                startWatch()
                await readActivity()
            } else {
                progress = nil
            }
        } catch {
            line = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
        }
    }

    /// The pages read again what a pause or a continue changed.
    func tellHeld() {
        for l in listening { l.heldChanged() }
    }

    // MARK: The cards

    /// One card per agent: those with an action today first, then by the last action.
    public func cards() -> [AgentLogCard] {
        let now = now()
        let byName = Dictionary(activity.map { ($0.agent, $0) }, uniquingKeysWith: { a, _ in a })
        let known = Dictionary((state?.agents ?? []).map { ($0.name, $0) }, uniquingKeysWith: { a, _ in a })
        var names = state?.readable ?? []
        for n in activity.map(\.agent) + (state?.agents ?? []).map(\.name) where !names.contains(n) { names.append(n) }
        let made = names.map { name -> (AgentLogCard, Date) in
            let a = byName[name]
            let s = known[name]
            let last = [a?.last?.last, s?.last].compactMap { $0 }.max()
            let isWorking = !(a?.open.isEmpty ?? true) || last.map { now.timeIntervalSince($0) < Self.workingSeconds } == true
            let quiet = !isWorking && (last.map { now.timeIntervalSince($0) > Self.keptSeconds } ?? true)
            let action = a?.open.last ?? a?.last
            let project = action?.project ?? ""
            let kind = action.map { AgentLogText.kind($0.kind) }
            var problems: [String] = []
            if let e = s?.error, !e.isEmpty { problems.append(AgentLogText.oneLine(e)) }
            if let n = s?.unreadable, n > 0 { problems.append(AgentLogText.unreadable(n)) }
            problems = problems.map { $0.hasSuffix(".") ? String($0.dropLast()) : $0 }
            // What `agentlog_held` said is newer than the activity.
            let paused = control.heldKnown ? control.held.contains { $0.agent == name } : a?.state == "paused"
            var card = AgentLogCard(
                name: AgentLogText.oneLine(name), working: isWorking && !paused, paused: paused,
                when: paused ? AgentControlText.paused : isWorking ? AgentLogText.working : quiet ? AgentLogText.unused
                    : AgentLogText.ago(last ?? now, now: now),
                quiet: quiet && !paused,
                project: project.isEmpty ? "" : AgentLogText.oneLine((project as NSString).lastPathComponent),
                projectPath: AgentLogText.oneLine(project, limit: 1024),
                symbol: kind?.symbol ?? "", kindWord: kind?.word ?? "",
                line: action.map { AgentLogText.oneLine([$0.tool, $0.target].filter { !$0.isEmpty }.joined(separator: "  ")) } ?? "",
                today: a?.today ?? 0, marked: a?.marked ?? 0, high: a?.high ?? 0,
                problem: problems.joined(separator: ". "),
                session: action.flatMap {
                    $0.session.isEmpty ? nil
                        : AgentLogSessionRef(agent: $0.agent,
                                             session: $0.parentSession.isEmpty ? $0.session : $0.parentSession)
                })
            card.cut = control.cuts.contains { $0.agent == name }
            return (card, last ?? .distantPast)
        }
        return made.sorted { l, r in
            let (lt, rt) = (l.0.today > 0, r.0.today > 0)
            if lt != rt { return lt }
            if l.1 != r.1 { return l.1 > r.1 }
            return l.0.name < r.0.name
        }.map(\.0)
    }
}

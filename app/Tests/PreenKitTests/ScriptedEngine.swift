import Foundation
@testable import PreenKit

/// One step of a scripted answer.
enum Step {
    case event(EngineEvent)
    case fail(EngineError)
    /// Keep the stream open until the test pushes more or cancel arrives.
    case hold
}

/// One thing the test sends to a held stream.
private enum HeldAction {
    case event(EngineEvent)
    case finish
    case fail(EngineError)
}

/// Holds one answer back until the test opens it.
final class Latch: @unchecked Sendable {
    private let lock = NSLock()
    private var opened = false
    private var waiting: [CheckedContinuation<Void, Never>] = []

    func wait() async {
        await withCheckedContinuation { c in
            let now = lock.withLock { () -> Bool in
                if !opened { waiting.append(c) }
                return opened
            }
            if now { c.resume() }
        }
    }

    func open() {
        let list = lock.withLock { () -> [CheckedContinuation<Void, Never>] in
            opened = true
            defer { waiting = [] }
            return waiting
        }
        for c in list { c.resume() }
    }
}

/// A stand-in for the engine client. Each request kind has a script; the
/// requests it receives are recorded. Like EngineClient, an engine exit
/// (exitEngine) ends every stream still open, so nothing waits on a stream
/// that no one will finish.
final class ScriptedEngine: EngineService, @unchecked Sendable {
    private let lock = NSLock()
    private var _requests: [EngineRequest] = []
    private var _netNames: [Bool] = []
    private var scripts: [String: [Step]] = [:]
    private var queues: [String: [[Step]]] = [:]
    /// The held stream that is still open, if any.
    private var held: AsyncThrowingStream<EngineEvent, Error>.Continuation?
    /// What the test sent while no held stream was open, in order. A model
    /// may show its waiting state before its request reaches the engine, so
    /// the next held stream receives these first.
    private var early: [HeldAction] = []
    private var open: [AsyncThrowingStream<EngineEvent, Error>.Continuation] = []
    /// Every stream that was held, in the order the requests came, for a test that holds two at once.
    private var heldStreams: [AsyncThrowingStream<EngineEvent, Error>.Continuation] = []
    private var exited: EngineExit?
    private var openError: EngineError?
    private var openErrors: [String: EngineError] = [:]
    private var counter = 0
    private var latches: [String: [Latch?]] = [:]
    private var gates: [String: AsyncStream<Void>] = [:]
    private var gateReleases: [String: AsyncStream<Void>.Continuation] = [:]

    private(set) var exits: AsyncStream<EngineExit>
    private(set) var exitContinuation: AsyncStream<EngineExit>.Continuation
    /// How many times the client was made ready for a new process.
    private(set) var restarts = 0
    var helloResult: Result<HelloEvent, EngineError> =
        .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t"))
    var log: [String] = []
    /// Events sent to a held stream when cancel arrives.
    var onCancel: [EngineEvent] = []
    /// What a skip of one step (the Overview's `cancel` with a step) throws, when set.
    var stepCancelError: EngineError?

    init() {
        (exits, exitContinuation) = AsyncStream.makeStream(of: EngineExit.self)
    }

    var requests: [EngineRequest] { lock.withLock { _requests } }
    /// The id the last stream of one kind of request was given.
    func id(of type: String) -> String? { lock.withLock { _ids[type] } }
    private var _ids: [String: String] = [:]
    /// The `names` value of every net_snapshot request, in order.
    var netSnapshotNames: [Bool] { lock.withLock { _netNames } }

    func script(_ type: String, _ steps: [Step]) { lock.withLock { scripts[type] = steps } }
    /// Answers for the next requests of one kind, one script each, in order.
    /// When the queue is used up the plain script answers.
    func scriptEach(_ type: String, _ answers: [[Step]]) { lock.withLock { queues[type] = answers } }
    /// Makes quit() or free() wait before it sends, until released: the
    /// request is not recorded while it waits.
    func gateQuit() { gate("quit") }
    func releaseQuit() { release("quit") }
    func gateStartupChange() { gate("startup_change") }
    func releaseStartupChange() { release("startup_change") }
    func gateRestart() { gate("restart") }
    func releaseRestart() { release("restart") }
    func gateFree() { gate("free") }
    func releaseFree() { release("free") }
    private func gate(_ type: String) {
        let (stream, cont) = AsyncStream.makeStream(of: Void.self)
        lock.withLock { gates[type] = stream; gateReleases[type] = cont }
    }
    private func release(_ type: String) {
        let c = lock.withLock { () -> AsyncStream<Void>.Continuation? in defer { gates[type] = nil }; return gateReleases[type] }
        c?.yield(); c?.finish()
    }
    func failOpen(_ e: EngineError?) { lock.withLock { openError = e } }
    /// Makes opening one kind of request throw, as EngineClient does when it
    /// cannot send it. The request is still recorded as attempted.
    func failOpen(_ type: String, _ e: EngineError?) { lock.withLock { openErrors[type] = e } }

    /// What EngineClient does when the process ends: every open stream ends
    /// with engineExited, later requests fail, and the exit is reported once.
    func exitEngine(_ e: EngineExit) {
        let streams: [AsyncThrowingStream<EngineEvent, Error>.Continuation] = lock.withLock {
            guard exited == nil else { return [] }
            exited = e
            defer { open = []; held = nil; early = [] }
            return open
        }
        for c in streams { c.finish(throwing: EngineError.engineExited(e)) }
        exitContinuation.yield(e)
        exitContinuation.finish()
    }

    /// Pushes an event into the held stream. With no held stream open yet,
    /// the event waits for the next one, so it is never lost.
    func push(_ e: EngineEvent) { send(.event(e)) }
    /// Ends the held stream, or the next one if none is open yet.
    func finishHeld() { send(.finish) }
    func failHeld(_ e: EngineError) { send(.fail(e)) }
    /// Sends `events` to the nth held stream (counting from 0, in the order the requests came) and ends
    /// it, while the other held streams stay open.
    func releaseHeld(at index: Int, events: [EngineEvent] = []) {
        let c = lock.withLock { index < heldStreams.count ? heldStreams[index] : nil }
        for e in events { c?.yield(e) }
        c?.finish()
    }

    private func send(_ a: HeldAction) {
        lock.withLock {
            if exited != nil { return }
            if held == nil { early.append(a) } else { apply(a) }
        }
    }

    /// Hands one action to the held stream; a stream that ends is no longer
    /// held. Called with the lock taken, so actions keep their order.
    private func apply(_ a: HeldAction) {
        guard let c = held else { return }
        switch a {
        case .event(let e): c.yield(e)
        case .finish: c.finish(); held = nil
        case .fail(let e): c.finish(throwing: e); held = nil
        }
    }

    private func open(_ req: EngineRequest) throws -> EngineCall {
        let steps: [Step] = try lock.withLock {
            if let e = exited { throw EngineError.engineExited(e) }
            if let e = openError { throw e }
            _requests.append(req)
            if let e = openErrors[req.type] { throw e }
            counter += 1
            _ids[req.type] = "c\(counter)"
            if var q = queues[req.type], !q.isEmpty {
                let next = q.removeFirst()
                queues[req.type] = q
                return next
            }
            return scripts[req.type] ?? []
        }
        let (stream, cont) = AsyncThrowingStream<EngineEvent, Error>.makeStream()
        var hold = false
        for s in steps {
            switch s {
            case .event(let e): cont.yield(e)
            case .fail(let e): cont.finish(throwing: e); return EngineCall(id: "c\(counter)", events: stream)
            case .hold: hold = true
            }
        }
        if hold {
            lock.withLock {
                held = cont
                open.append(cont)
                heldStreams.append(cont)
                // What the test sent before this stream opened goes in first,
                // up to the end of the stream; the rest waits for the next one.
                while held != nil, !early.isEmpty { apply(early.removeFirst()) }
            }
        } else {
            cont.finish()
        }
        return EngineCall(id: "c\(counter)", events: stream)
    }

    func hello() async throws -> HelloEvent { try helloResult.get() }
    func scan(modules: [String]) async throws -> EngineCall { try open(.scan(modules: modules)) }
    /// A request that names open apps is recorded as `.withOwners`; without any it is the plain request.
    private func owned(_ r: EngineRequest, _ owners: [String]) -> EngineRequest {
        owners.isEmpty ? r : .withOwners(r, quitOwners: owners)
    }
    func plan(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
              quitOwners: [String]) async throws -> EngineCall {
        try open(owned(.plan(session: session, items: items, confirmed: confirmed, removal: removal), quitOwners))
    }
    func execute(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                 quitOwners: [String]) async throws -> EngineCall {
        try open(owned(.execute(plan: plan, dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent), quitOwners))
    }
    func ignore(_ op: IgnoreOp, module: String, path: String?) async throws -> EngineCall {
        try open(.ignore(op: op, module: module, path: path))
    }
    func roots(_ op: RootsOp, module: String, path: String?) async throws -> EngineCall {
        try open(.roots(op: op, module: module, path: path))
    }
    func status() async throws -> EngineCall { try open(.status) }
    func memory() async throws -> EngineCall { try open(.memory) }
    func vitals(trash: Bool) async throws -> EngineCall { try open(.vitals(trash: trash)) }
    func quit(snapshot: String, row: String, force: Bool) async throws -> EngineCall {
        if let gate = lock.withLock({ gates["quit"] }) { for await _ in gate { break } }
        return try open(.quit(snapshot: snapshot, row: row, force: force))
    }
    func free() async throws -> EngineCall {
        if let gate = lock.withLock({ gates["free"] }) { for await _ in gate { break } }
        return try open(.free)
    }
    func startup() async throws -> EngineCall { try open(.startup) }
    func startupChange(snapshot: String, row: String, action: StartupAction, dryRun: Bool) async throws -> EngineCall {
        if let gate = lock.withLock({ gates["startup_change"] }) { for await _ in gate { break } }
        return try open(.startupChange(snapshot: snapshot, row: row, action: action, dryRun: dryRun))
    }
    func cancel(_ requestID: String) async throws {
        if let e = lock.withLock({ exited }) { throw EngineError.engineExited(e) }
        lock.withLock {
            _requests.append(.cancel(target: requestID))
            guard held != nil else { return }
            for e in onCancel { apply(.event(e)) }
            if !onCancel.isEmpty { apply(.finish) }
        }
    }
    func recentLog() async -> [String] { log }
    func stop() async {}
    /// What EngineClient does: after an exit the next hello starts a new process, so
    /// requests work again and the exit of that process is reported on a new stream.
    func restart() async {
        if let gate = lock.withLock({ gates["restart"] }) { for await _ in gate { break } }
        lock.withLock {
            restarts += 1
            exited = nil; open = []; held = nil; early = []
            (exits, exitContinuation) = AsyncStream.makeStream(of: EngineExit.self)
        }
    }

    // The Overview requests. They are recorded like the others; a skip of one
    // step only records itself and ends nothing.
    func scanOverview(skip: [String]) async throws -> EngineCall { try open(.overviewScan(skip: skip)) }
    func scanOverview(skip: [String], only: [String], base: String) async throws -> EngineCall {
        guard !only.isEmpty, !base.isEmpty else { return try open(.overviewScan(skip: skip)) }
        return try open(.overviewScanPart(only: only, base: base))
    }
    func planOverview(session: String, items: [String], confirmed: [String: Bool],
                      startup: OverviewStartupRequest?, quitOwners: [String]) async throws -> EngineCall {
        try open(owned(.overviewPlan(session: session, items: items, confirmed: confirmed, startup: startup), quitOwners))
    }
    func executeOverview(plan: String, dryRun: Bool, startupCount: Int?, quitOwners: [String]) async throws -> EngineCall {
        try open(owned(.overviewExecute(plan: plan, dryRun: dryRun, startupCount: startupCount), quitOwners))
    }
    // The quit to uninstall and the permissions: recorded like the others. The
    // plan and the run keep the scripts of "plan" and "execute".
    func planApps(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
                  quitApps: [String], settingsApps: [String], quitOwners: [String]) async throws -> EngineCall {
        try open(owned(.planApps(session: session, items: items, confirmed: confirmed, removal: removal,
                                 quitApps: quitApps, settingsApps: settingsApps), quitOwners))
    }
    func executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                     quitApps: [String], settingsApps: [String], quitOwners: [String]) async throws -> EngineCall {
        try open(owned(.executeApps(plan: plan, dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent,
                                    quitApps: quitApps, settingsApps: settingsApps), quitOwners))
    }
    func quitDecision(plan: String, appKey: String, pending: Int, decision: QuitAnswer) async throws -> EngineCall {
        try open(.quitDecision(plan: plan, appKey: appKey, pending: pending, decision: decision))
    }
    func permissions() async throws -> EngineCall { try open(.permissions) }
    func agentsScan(projects: [String]) async throws -> EngineCall { try open(.agentsScan(projects: projects)) }
    func agentsIgnore(_ action: AgentsIgnoreAction, entry: AgentsKeepEntry?) async throws -> EngineCall {
        try open(.agentsIgnore(action: action, entry: entry))
    }
    func agentsPlan(path: String, sha256: String) async throws -> EngineCall { try open(.agentsPlan(path: path, sha256: sha256)) }
    func agentsExecute(plan: String, dryRun: Bool) async throws -> EngineCall { try open(.agentsExecute(plan: plan, dryRun: dryRun)) }
    func extensionsList() async throws -> EngineCall { try open(.extensionsList) }
    func extensionSet(item: String, on: Bool) async throws -> EngineCall { try open(.extensionSet(item: item, on: on)) }
    func updatesCheck() async throws -> EngineCall { try open(.updatesCheck) }
    func selfCheck() async throws -> EngineCall { try open(.selfCheck) }
    func selfFetch(newVersion: String) async throws -> EngineCall { try open(.selfFetch(newVersion: newVersion)) }
    func updateInstall(id: String, newVersion: String, onlyClosed: Bool) async throws -> EngineCall {
        try open(.updateInstall(id: id, newVersion: newVersion, onlyClosed: onlyClosed))
    }
    func maintenanceState() async throws -> EngineCall { try open(.maintenanceState) }
    func maintenanceRun(task: MaintenanceTask) async throws -> EngineCall { try open(.maintenanceRun(task: task)) }
    func snapshotsDelete(ids: [String]) async throws -> EngineCall { try open(.snapshotsDelete(ids: ids)) }
    func wifiList() async throws -> EngineCall { try open(.wifiList) }
    func wifiForget(ids: [String]) async throws -> EngineCall { try open(.wifiForget(ids: ids)) }
    func agentsText(path: String, sha256: String) async throws -> EngineCall { try open(.agentsText(path: path, sha256: sha256)) }
    func permissionsReset(snapshot: String, app: String, services: [String], dryRun: Bool) async throws -> EngineCall {
        try open(.permissionsReset(snapshot: snapshot, app: app, services: services, dryRun: dryRun))
    }
    func scanImages(folder: String?, minSize: Int64, recentDays: Int) async throws -> EngineCall {
        try open(.scanImages(folder: folder, minSize: minSize, recentDays: recentDays))
    }
    func planSimilar(session: String, groups: [SimilarGroup], confirmed: [String: Bool],
                     confirmedCount: Int?) async throws -> EngineCall {
        try open(.planSimilar(session: session, groups: groups, confirmed: confirmed, confirmedCount: confirmedCount))
    }
    // Large Files: recorded as the requests they are. They keep the scripts of "scan" and "plan".
    func scanFiles(folder: String?, minSize: Int64, recentDays: Int, duplicates: Bool, sizes: Bool) async throws -> EngineCall {
        try open(.scanFiles(folder: folder, minSize: minSize, recentDays: recentDays, duplicates: duplicates, sizes: sizes))
    }
    func planFiles(session: String, items: [String], confirmed: [String: Bool], confirmedCount: Int?) async throws -> EngineCall {
        try open(.planFiles(session: session, items: items, confirmed: confirmed, confirmedCount: confirmedCount))
    }
    func rootRestore(record: String, dryRun: Bool) async throws -> EngineCall {
        try open(.rootRestore(record: record, dryRun: dryRun))
    }
    func startupReset(dryRun: Bool) async throws -> EngineCall {
        try open(.startupReset(dryRun: dryRun))
    }
    // Protection: recorded like the others. The list and the remove share the script of "protect_ignore".
    func protectScan() async throws -> EngineCall { try open(.protectScan) }
    func protectPlan(scan: String, picks: [String], keeps: [String], deletePermanently: Bool) async throws -> EngineCall {
        try open(.protectPlan(scan: scan, picks: picks, keeps: keeps, deletePermanently: deletePermanently))
    }
    func protectExecute(plan: String, dryRun: Bool, confirmedCount: Int?) async throws -> EngineCall {
        try open(.protectExecute(plan: plan, dryRun: dryRun, confirmedCount: confirmedCount))
    }
    func protectCheck(path: String) async throws -> EngineCall { try open(.protectCheck(path: path)) }
    func protectKeepList() async throws -> EngineCall { try open(.protectIgnoreList) }
    func protectQuarantine(root: Bool) async throws -> EngineCall { try open(.protectQuarantine(root: root)) }
    func protectRestore(record: String, dryRun: Bool, root: Bool) async throws -> EngineCall {
        try open(.protectRestore(record: record, dryRun: dryRun, root: root))
    }
    func protectRootPlan(picks: [String]) async throws -> EngineCall { try open(.protectRootPlan(picks: picks)) }
    func protectFile(path: String) async throws -> EngineCall { try open(.protectFile(path: path)) }
    func protectRootPlan(finding: String) async throws -> EngineCall {
        try open(.protectRootPlanFinding(finding: finding))
    }
    func protectRootExecute(plan: String, dryRun: Bool) async throws -> EngineCall {
        try open(.protectRootExecute(plan: plan, dryRun: dryRun))
    }
    func protectKeepRemove(_ entry: ProtectKeepEntry) async throws -> EngineCall {
        try open(.protectIgnoreRemove(entry: entry))
    }
    // Network: recorded like the others, one script each ("net_snapshot", "net_map").
    func netSnapshot(names: Bool) async throws -> EngineCall {
        lock.withLock { _netNames.append(names) }
        return try open(.netSnapshot)
    }
    func netMap() async throws -> EngineCall { try open(.netMap) }
    // The network history: one script per request type ("net_live", "net_history", "net_history_clear"). The answer
    // is read as the client reads it.
    // The agent log.
    func agentlogState() async throws -> AgentLogState { try await AgentLogReply.state(of: try open(.agentlogState)) }
    func agentlogSet(on: Bool, keep: AgentLogKeep) async throws -> AgentLogState {
        try await AgentLogReply.state(of: try open(.agentlogSet(on: on, keep: keep)))
    }
    func agentlogClear() async throws -> AgentLogState { try await AgentLogReply.state(of: try open(.agentlogClear)) }
    func agentlogActivity() async throws -> AgentLogActivity {
        try await AgentLogReply.activity(of: try open(.agentlogActivity))
    }
    func agentlogWatch() async throws -> EngineCall { try open(.agentlogWatch) }
    func agentWatchLooking(_ looking: Bool) async throws {
        _ = try await AgentLogReply.looking(of: try open(.agentWatchLooking(looking)))
    }
    // The pages of a session. An answer can be held back by a latch that, unlike a held stream, a cancelled
    // task does not leave: that is how an answer comes late.
    private func late<T: Sendable>(_ req: EngineRequest,
                                   _ read: @escaping @Sendable (EngineCall) async throws -> T) async throws -> T {
        let call = try open(req)
        let latch = lock.withLock { () -> Latch? in
            guard var list = latches[req.type], !list.isEmpty else { return nil }
            let first = list.removeFirst()
            latches[req.type] = list
            return first
        }
        await latch?.wait()
        return try await Task { try await read(call) }.value
    }
    func agentlogControl(_ action: AgentControlAction, agent: String,
                         session: String) async throws -> AgentLogControlResult {
        try await late(.agentlogControl(action, agent: agent, session: session)) { try await AgentLogReply.control(of: $0) }
    }
    func agentlogHeld() async throws -> AgentLogHeld {
        try await late(.agentlogHeld) { try await AgentLogReply.held(of: $0) }
    }
    func agentlogCuts() async throws -> AgentLogCuts {
        try await late(.agentlogCuts) { try await AgentLogReply.cuts(of: $0) }
    }
    func agentlogHoldList(agent: String, session: String) async throws -> AgentLogHoldList {
        try await late(.agentlogHoldList(agent: agent, session: session)) { try await AgentLogReply.holdList(of: $0) }
    }
    func agentlogHold(plan: String, ids: [String], apply: Bool) async throws -> AgentLogHoldResult {
        try await late(.agentlogHold(plan: plan, ids: ids, apply: apply)) { try await AgentLogReply.hold(of: $0) }
    }
    /// The next requests of one kind wait, one latch each, in order; nil lets one through.
    func delay(_ type: String, _ list: [Latch?]) { lock.withLock { latches[type] = list } }
    func agentlogList(_ filter: AgentLogFilter, limit: Int, page: String) async throws -> AgentLogList {
        try await late(.agentlogList(filter: filter, limit: limit, page: page)) { try await AgentLogReply.list(of: $0) }
    }
    func agentlogExport(_ filter: AgentLogFilter, format: String, path: String) async throws -> AgentLogExported {
        try await late(.agentlogExport(filter: filter, format: format, path: path)) {
            try await AgentLogReply.exported(of: $0)
        }
    }
    func agentlogRuns(_ filter: AgentLogFilter, limit: Int, page: String) async throws -> AgentLogSessions {
        try await late(.agentlogRuns(filter: filter, limit: limit, page: page)) { try await AgentLogReply.sessions(of: $0) }
    }
    func agentlogSession(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogSessionInfo {
        try await late(.agentlogSession(agent: agent, session: session, span: span)) { try await AgentLogReply.session(of: $0) }
    }
    func agentlogLanes(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogLanes {
        try await late(.agentlogLanes(agent: agent, session: session, span: span)) { try await AgentLogReply.lanes(of: $0) }
    }
    func agentlogSteps(agent: String, session: String, query: AgentLogStepQuery) async throws -> AgentLogSteps {
        try await late(.agentlogSteps(agent: agent, session: session, query: query)) { try await AgentLogReply.steps(of: $0) }
    }
    func agentlogStep(agent: String, session: String, id: String) async throws -> AgentLogStepDetail {
        try await late(.agentlogStep(agent: agent, session: session, id: id)) { try await AgentLogReply.step(of: $0) }
    }
    func agentlogFiles(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogFiles {
        try await late(.agentlogFiles(agent: agent, session: session, span: span)) { try await AgentLogReply.files(of: $0) }
    }
    func agentlogContext(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogContext {
        try await late(.agentlogContext(agent: agent, session: session, span: span)) { try await AgentLogReply.context(of: $0) }
    }
    func agentlogPrograms(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogPrograms {
        try await late(.agentlogPrograms(agent: agent, session: session, span: span)) { try await AgentLogReply.programs(of: $0) }
    }
    func netLive(after: Int) async throws -> NetLiveEvent { try await NetHistoryReply.live(of: open(.netLive(after: after))) }
    func netHistory(app: String, before: String, limit: Int) async throws -> NetHistoryEvent {
        try await NetHistoryReply.history(of: open(.netHistory(app: app, before: before, limit: limit)))
    }
    func netHistoryClear() async throws -> NetLiveEvent { try await NetHistoryReply.live(of: open(.netHistoryClear)) }
    func netHistoryRecord(_ on: Bool) async throws -> NetLiveEvent {
        try await NetHistoryReply.live(of: open(.netHistoryRecord(on: on)))
    }
    // The firewall: recorded like the others, one script per request type ("fw_list", "fw_change", "fw_enable",
    // "fw_lists"). The answer is read as the client reads it.
    func firewallStrict(_ on: Bool) async throws -> FwState { try await FirewallReply.state(of: open(.fwStrict(on: on))) }
    func firewallAsks() async throws -> FwAsksEvent { try await FirewallReply.asks(of: open(.fwAsks)) }
    func firewallAnswer(question: UInt64, allow: Bool) async throws {
        try await FirewallReply.answered(of: open(.fwAnswer(question: question, allow: allow)))
    }
    func firewallState() async throws -> FwState { try await FirewallReply.state(of: open(.fwList)) }
    func firewallAdd(_ rule: FwNewRule) async throws -> FwState {
        try await FirewallReply.state(of: open(.fwChange(change: "add", rule: rule, ruleID: nil)))
    }
    func firewallRemove(id: String) async throws -> FwState {
        try await FirewallReply.state(of: open(.fwChange(change: "remove", rule: nil, ruleID: id)))
    }
    func firewallEnable(_ on: Bool) async throws -> FwState { try await FirewallReply.state(of: open(.fwEnable(on: on))) }
    func firewallList(_ list: String, on: Bool) async throws -> FwState {
        try await FirewallReply.state(of: open(.fwLists(list: list, on: on)))
    }
    func firewallListImport(path: String, name: String, action: String) async throws -> FwState {
        try await FirewallReply.state(of: open(.fwListImport(path: path, name: name, action: action)))
    }
    func firewallListRemove(id: String) async throws -> FwState { try await FirewallReply.state(of: open(.fwListRemove(id: id))) }
    func firewallListExport(id: String, path: String) async throws -> FwExported {
        try await FirewallReply.exported(of: open(.fwListExport(id: id, path: path)))
    }
    func firewallListSearch(id: String, query: String, offset: Int) async throws -> FwListFound {
        try await FirewallReply.found(of: open(.fwListSearch(id: id, query: query, offset: offset)))
    }
    func firewallCategory(_ category: String, on: Bool) async throws -> FwState {
        try await FirewallReply.state(of: open(.fwCategory(category: category, on: on)))
    }
    func firewallLog(filter: String, before: String, limit: Int) async throws -> FwLogPage {
        try await FirewallReply.log(of: open(.fwLog(filter: filter, before: before, limit: limit)))
    }
    func firewallRuleSet(id: String, on: Bool) async throws -> FwState {
        try await FirewallReply.state(of: open(.fwRuleSet(id: id, on: on)))
    }
    func geoSearch(query: String, limit: Int) async throws -> GeoPlacesPage {
        try await FirewallReply.places(of: open(.geoSearch(query: query, limit: limit)))
    }
    func netShapes(codes: [String]) async throws -> NetShapesPage {
        try await FirewallReply.shapes(of: open(.netShapes(codes: codes)))
    }
    func cancel(_ requestID: String, step: String) async throws {
        if let e = lock.withLock({ exited }) { throw EngineError.engineExited(e) }
        if let e = stepCancelError { throw e }
        lock.withLock { _requests.append(.cancelStep(target: requestID, step: step)) }
    }
}

// MARK: Event builders

func item(_ id: String, group: String = "g1", risk: String = "safe", size: Int64 = 100, pre: Bool = true,
          partial: Bool = false, blocked: String = "", by: String = "") -> ItemBody {
    ItemBody(id: id, path: "/Users/t/\(id)", rule: "r", module: "cleanup", group: group, title: "T \(id)",
             risk: risk, remove: "delete", preselected: pre, sizeOnDisk: size, nominalSize: size,
             partial: partial, blocked: blocked, blockedBy: by)
}

func scanSteps(_ items: [ItemBody], groups: [GroupBody], state: String = "finished") -> [Step] {
    items.map { Step.event(.item(ItemEvent(requestID: "x", item: $0))) } + [
        .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: state, groups: groups,
                                       free: FreeBody(raw: 1000, withPurgeable: 2000))))
    ]
}

func group(_ id: String, title: String? = "Group", items: Int, size: Int64, state: String = "ok") -> GroupBody {
    GroupBody(id: id, title: title, items: items, size: size, state: state)
}

func scanDone(state: String = "cancelled") -> EngineEvent {
    .scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: state))
}

func planReady(accepted: [String], rejected: [RejectedBody] = []) -> Step {
    .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
                                     accepted: accepted.map { AcceptedBody(item: $0, action: "delete") },
                                     rejected: rejected)))
}

/// A result as the engine sends it; dry run by default, as the model starts.
func result(_ id: String, _ state: String, reason: String = "", bytes: Int64 = 0, dry: Bool = true) -> Step {
    .event(.result(ResultEvent(requestID: "x", item: id, path: "/Users/t/\(id)", state: state, reason: reason,
                               bytes: bytes, dryRun: dry)))
}

func runDone(_ s: SummaryBody, before: FreeBody? = nil, after: FreeBody? = nil, error: ErrorBody? = nil) -> Step {
    .event(.runDone(RunDoneEvent(requestID: "x", summary: s, error: error, freeBefore: before, freeAfter: after)))
}

func errorStep(_ msg: String) -> Step { .event(.error(ErrorEvent(requestID: "x", code: "bad", message: msg))) }

/// Developer mode on, kept in memory: the tests that expect Dry run to start on use it.
/// Nothing here reads the real user defaults.
@MainActor
func kitDevPrefs() -> Preferences {
    Preferences(store: MemoryPreferenceStore([Preferences.developerModeKey: true]))
}

// MARK: Shorthand for the one question of a clean

/// What each test has decided so far in the one question, by model.
@MainActor private var askDecided: [ObjectIdentifier: Set<String>] = [:]

@MainActor extension ModuleModel {
    /// The first item of the open question that asks first.
    var currentConfirmation: Confirmation? { pendingConfirmations.first }
    /// True once the question has been on screen for the arming time.
    var canAnswerYes: Bool { promptIsArmed }

    /// Decides one item of the question (its switch on or off). When every item
    /// has been decided, the question is confirmed. A yes before the question
    /// is armed changes nothing.
    func answerConfirmation(itemID: String, yes: Bool) async {
        guard pendingConfirmations.contains(where: { $0.itemID == itemID }) else { return }
        if yes && !promptIsArmed { return }
        setAsk(itemID, on: yes)
        let key = ObjectIdentifier(self)
        askDecided[key, default: []].insert(itemID)
        if Set(pendingConfirmations.map(\.itemID)).isSubset(of: askDecided[key] ?? []) {
            askDecided[key] = nil
            await confirmClean()
        }
    }
}

@MainActor extension OverviewModel {
    /// The first item that asks first in the open confirmation.
    var currentConfirmation: Confirmation? { currentAsk }
    /// True once the one confirmation has been on screen for the arming time.
    var canAnswerYes: Bool { canConfirmPlan }

    /// Decides one item of the confirmation (its switch on or off). The yes is a
    /// separate step: `confirmPlan()`.
    func answerConfirmation(itemID: String, yes: Bool) async {
        setAsk(itemID, on: yes)
    }
}

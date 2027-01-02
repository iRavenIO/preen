import Foundation
@testable import PreenKit

/// A scripted stand-in for the engine, for rendering screens. It never starts a
/// process and never touches a file. One request kind has one script; a `hold`
/// keeps that stream open until the test finishes it.
final class ScreenEngine: EngineService, @unchecked Sendable {
    enum Step {
        case event(EngineEvent)
        case hold
    }

    private let lock = NSLock()
    private var scripts: [String: [Step]] = [:]
    private var held: AsyncThrowingStream<EngineEvent, Error>.Continuation?
    private var counter = 0
    let exits: AsyncStream<EngineExit>
    private let exitContinuation: AsyncStream<EngineExit>.Continuation
    var helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
        HelloModule(id: "cleanup", title: "Cleanup",
                    summary: "Clear out caches, logs and leftovers that are safe to remove.")
    ])
    var log: [String] = []
    private var sent: [String] = []
    private var controlAsks: [String] = []
    struct Executed: Equatable { var dryRun: Bool; var removal: Removal; var confirmedPermanent: Int? }
    private var plans: [Removal] = []
    private var planAsks: [(items: [String], confirmed: [String: Bool])] = []
    private var executes: [Executed] = []
    private var ownerAsks: [[String]] = []
    /// The `quit_owners` list of each plan request, in order.
    var quitOwnerRequests: [[String]] { lock.withLock { ownerAsks } }
    /// The removal of every plan request, and the fields of every execute request.
    var planRemovals: [Removal] { lock.withLock { plans } }
    /// The items and the confirmed map of every plan request.
    var planRequests: [(items: [String], confirmed: [String: Bool])] { lock.withLock { planAsks } }
    var executed: [Executed] { lock.withLock { executes } }
    /// The kind of every request that reached the engine, in order.
    var requestTypes: [String] { lock.withLock { sent } }
    private var cancelled: [String] = []
    private var skipped: [String] = []
    private var cancelEvents: [EngineEvent] = []
    private var overviewPlans: [(items: [String], confirmed: [String: Bool], startup: OverviewStartupRequest?)] = []
    private var queues: [String: [[Step]]] = [:]
    private var overviewExecutes: [(dryRun: Bool, startupCount: Int?)] = []
    /// The id of every request that was cancelled, and every step that was skipped, in order.
    var cancels: [String] { lock.withLock { cancelled } }
    var skippedSteps: [String] { lock.withLock { skipped } }
    /// What the Overview's plan and execute requests asked for.
    var overviewPlanRequests: [(items: [String], confirmed: [String: Bool], startup: OverviewStartupRequest?)] { lock.withLock { overviewPlans } }
    var overviewExecuteRequests: [(dryRun: Bool, startupCount: Int?)] { lock.withLock { overviewExecutes } }
    /// Events the held stream gets when it is cancelled; it ends after them.
    func onCancel(_ events: [EngineEvent]) { lock.withLock { cancelEvents = events } }

    init() { (exits, exitContinuation) = AsyncStream.makeStream(of: EngineExit.self) }

    func script(_ type: String, _ steps: [Step]) { lock.withLock { scripts[type] = steps } }
    /// Answers for the next requests of one kind, one script each, in order. Then the plain script answers.
    func scriptEach(_ type: String, _ answers: [[Step]]) { lock.withLock { queues[type] = answers } }
    func finishHeld() { lock.withLock { held }?.finish() }
    /// Sends one event into the held stream, which stays open.
    func pushHeld(_ e: EngineEvent) { lock.withLock { held }?.yield(e) }

    private func open(_ type: String) -> EngineCall {
        let steps = lock.withLock { () -> [Step] in
            counter += 1; sent.append(type)
            if var q = queues[type], !q.isEmpty { let first = q.removeFirst(); queues[type] = q; return first }
            return scripts[type] ?? []
        }
        let (stream, cont) = AsyncThrowingStream<EngineEvent, Error>.makeStream()
        var hold = false
        for s in steps {
            switch s {
            case .event(let e): cont.yield(e)
            case .hold: hold = true
            }
        }
        if hold { lock.withLock { held = cont } } else { cont.finish() }
        return EngineCall(id: "c\(lock.withLock { counter })", events: stream)
    }

    func hello() async throws -> HelloEvent { helloResult }
    func scan(modules: [String]) async throws -> EngineCall { open("scan") }
    func plan(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
              quitOwners: [String]) async throws -> EngineCall {
        lock.withLock { plans.append(removal); planAsks.append((items, confirmed)); ownerAsks.append(quitOwners) }
        return open("plan")
    }
    func execute(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                 quitOwners: [String]) async throws -> EngineCall {
        lock.withLock { executes.append(Executed(dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent)) }
        return open("execute")
    }
    func ignore(_ op: IgnoreOp, module: String, path: String?) async throws -> EngineCall { open("ignore") }
    func roots(_ op: RootsOp, module: String, path: String?) async throws -> EngineCall { open("roots") }
    func status() async throws -> EngineCall { open("status") }
    func memory() async throws -> EngineCall { open("memory") }
    func vitals(trash: Bool) async throws -> EngineCall { open("vitals") }
    func quit(snapshot: String, row: String, force: Bool) async throws -> EngineCall { open("quit") }
    func free() async throws -> EngineCall { open("free") }
    func extensionsList() async throws -> EngineCall { open("extensions_list") }
    func extensionSet(item: String, on: Bool) async throws -> EngineCall { open("extension_set") }
    func updatesCheck() async throws -> EngineCall { open("updates_check") }
    func selfCheck() async throws -> EngineCall { open("self_check") }
    func selfFetch(newVersion: String) async throws -> EngineCall { open("self_fetch") }
    private var updates: [String] = []
    /// The id and version of every update that was asked for.
    var updateRequests: [String] { lock.withLock { updates } }
    func updateInstall(id: String, newVersion: String, onlyClosed: Bool) async throws -> EngineCall {
        lock.withLock { updates.append("\(id) \(newVersion)") }
        return open("update_install")
    }
    func maintenanceState() async throws -> EngineCall { open("maintenance_state") }
    func maintenanceRun(task: MaintenanceTask) async throws -> EngineCall { open("maintenance_run") }
    func snapshotsDelete(ids: [String]) async throws -> EngineCall { open("snapshots_delete") }
    func wifiList() async throws -> EngineCall { open("wifi_list") }
    func wifiForget(ids: [String]) async throws -> EngineCall { open("wifi_forget") }
    func startup() async throws -> EngineCall { open("startup") }
    func startupChange(snapshot: String, row: String, action: StartupAction, dryRun: Bool) async throws -> EngineCall { open("startup_change") }
    // The check of agent files: one script each, and a record of what was asked for.
    private var agentAsks: [String] = []
    var agentRequests: [String] { lock.withLock { agentAsks } }
    private func agents(_ type: String, _ ask: String) -> EngineCall {
        lock.withLock { agentAsks.append(ask) }
        return open(type)
    }
    func agentsScan(projects: [String]) async throws -> EngineCall { agents("agents_scan", "scan \(projects)") }
    func agentsIgnore(_ action: AgentsIgnoreAction, entry: AgentsKeepEntry?) async throws -> EngineCall {
        agents("agents_ignore", "\(action.rawValue) \(entry?.path ?? "") \(entry?.key ?? "")")
    }
    func agentsPlan(path: String, sha256: String) async throws -> EngineCall { agents("agents_plan", "plan \(path)") }
    func agentsExecute(plan: String, dryRun: Bool) async throws -> EngineCall { agents("agents_execute", "run \(plan) \(dryRun)") }
    func agentsText(path: String, sha256: String) async throws -> EngineCall { agents("agents_text", "text \(path)") }
    func cancel(_ requestID: String) async throws {
        lock.withLock {
            cancelled.append(requestID)
            guard let cont = held else { return }
            for e in cancelEvents { cont.yield(e) }
            if !cancelEvents.isEmpty { cont.finish(); held = nil }
        }
    }

    // The Overview's requests: one script each, and a record of what they asked for.
    func scanOverview(skip: [String]) async throws -> EngineCall { open("overview_scan") }
    func scanOverview(skip: [String], only: [String], base: String) async throws -> EngineCall { open("overview_scan") }
    func cancel(_ requestID: String, step: String) async throws { lock.withLock { skipped.append(step) } }
    func planOverview(session: String, items: [String], confirmed: [String: Bool],
                      startup: OverviewStartupRequest?, quitOwners: [String]) async throws -> EngineCall {
        lock.withLock { overviewPlans.append((items, confirmed, startup)) }
        return open("overview_plan")
    }
    func executeOverview(plan: String, dryRun: Bool, startupCount: Int?, quitOwners: [String]) async throws -> EngineCall {
        lock.withLock { overviewExecutes.append((dryRun, startupCount)) }
        return open("overview_execute")
    }
    // The quit to uninstall and the permissions: one script each, and a record of what was asked.
    struct AppsAsk: Equatable { var quitApps: [String]; var settingsApps: [String] }
    private var appPlanAsks: [AppsAsk] = []
    private var appRunAsks: [AppsAsk] = []
    private var decisionsSent: [(pending: Int, decision: QuitAnswer)] = []
    private var resetsSent: [(services: [String], dryRun: Bool)] = []
    var appPlanRequests: [AppsAsk] { lock.withLock { appPlanAsks } }
    var appRunRequests: [AppsAsk] { lock.withLock { appRunAsks } }
    var quitDecisions: [(pending: Int, decision: QuitAnswer)] { lock.withLock { decisionsSent } }
    var permissionResets: [(services: [String], dryRun: Bool)] { lock.withLock { resetsSent } }

    func planApps(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
                  quitApps: [String], settingsApps: [String], quitOwners: [String]) async throws -> EngineCall {
        lock.withLock { plans.append(removal); planAsks.append((items, confirmed)); ownerAsks.append(quitOwners); appPlanAsks.append(AppsAsk(quitApps: quitApps, settingsApps: settingsApps)) }
        return open("plan")
    }
    func executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                     quitApps: [String], settingsApps: [String], quitOwners: [String]) async throws -> EngineCall {
        lock.withLock { executes.append(Executed(dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent))
            appRunAsks.append(AppsAsk(quitApps: quitApps, settingsApps: settingsApps)) }
        return open("execute")
    }
    func quitDecision(plan: String, appKey: String, pending: Int, decision: QuitAnswer) async throws -> EngineCall {
        lock.withLock { decisionsSent.append((pending, decision)) }
        return open("quit_decision")
    }
    func permissions() async throws -> EngineCall { open("permissions") }
    func permissionsReset(snapshot: String, app: String, services: [String], dryRun: Bool) async throws -> EngineCall {
        lock.withLock { resetsSent.append((services, dryRun)) }
        return open("permissions_reset")
    }
    // Large Files: one script each ("scan" and "plan"), and a record of what was asked.
    struct FilesScanAsk: Equatable { var folder: String?; var minSize: Int64; var recentDays: Int }
    struct FilesPlanAsk: Equatable { var items: [String]; var confirmed: [String: Bool]; var count: Int? }
    private var filesScans: [FilesScanAsk] = []
    private var filesPlans: [FilesPlanAsk] = []
    var filesScanRequests: [FilesScanAsk] { lock.withLock { filesScans } }
    var filesPlanRequests: [FilesPlanAsk] { lock.withLock { filesPlans } }
    func scanImages(folder: String?, minSize: Int64, recentDays: Int) async throws -> EngineCall { open("scan") }
    func planSimilar(session: String, groups: [SimilarGroup], confirmed: [String: Bool],
                     confirmedCount: Int?) async throws -> EngineCall { open("plan") }
    func scanFiles(folder: String?, minSize: Int64, recentDays: Int, duplicates: Bool, sizes: Bool) async throws -> EngineCall {
        lock.withLock { filesScans.append(FilesScanAsk(folder: folder, minSize: minSize, recentDays: recentDays)) }
        return open("scan")
    }
    private var restoreAsks: [(record: String, dryRun: Bool)] = []
    /// Every restore asked for, in order: the record and whether it was a dry run.
    var restoreRequests: [(record: String, dryRun: Bool)] { lock.withLock { restoreAsks } }
    func rootRestore(record: String, dryRun: Bool) async throws -> EngineCall {
        lock.withLock { restoreAsks.append((record, dryRun)) }
        return open("root_restore")
    }
    func planFiles(session: String, items: [String], confirmed: [String: Bool], confirmedCount: Int?) async throws -> EngineCall {
        lock.withLock { filesPlans.append(FilesPlanAsk(items: items, confirmed: confirmed, count: confirmedCount)) }
        return open("plan")
    }
    // Protection: one script each, and a record of what the plan and the run asked for.
    struct ProtectPlanAsk: Equatable { var picks: [String]; var keeps: [String]; var deletePermanently: Bool }
    struct ProtectRunAsk: Equatable { var plan: String; var dryRun: Bool; var confirmedCount: Int? }
    private var protectPlans: [ProtectPlanAsk] = []
    private var protectRuns: [ProtectRunAsk] = []
    private var keepRemoved: [ProtectKeepEntry] = []
    var keepRemovals: [ProtectKeepEntry] { lock.withLock { keepRemoved } }
    var protectPlanRequests: [ProtectPlanAsk] { lock.withLock { protectPlans } }
    var protectRunRequests: [ProtectRunAsk] { lock.withLock { protectRuns } }
    func protectScan() async throws -> EngineCall { open("protect_scan") }
    func protectPlan(scan: String, picks: [String], keeps: [String], deletePermanently: Bool) async throws -> EngineCall {
        lock.withLock { protectPlans.append(ProtectPlanAsk(picks: picks, keeps: keeps, deletePermanently: deletePermanently)) }
        return open("protect_plan")
    }
    func protectExecute(plan: String, dryRun: Bool, confirmedCount: Int?) async throws -> EngineCall {
        lock.withLock { protectRuns.append(ProtectRunAsk(plan: plan, dryRun: dryRun, confirmedCount: confirmedCount)) }
        return open("protect_execute")
    }
    func protectFile(path: String) async throws -> EngineCall { open("protect_file") }
    func protectCheck(path: String) async throws -> EngineCall { open("protect_check") }
    func protectKeepList() async throws -> EngineCall { open("protect_ignore") }
    func protectRootPlan(picks: [String]) async throws -> EngineCall { open("protect_root_plan") }
    func protectRootExecute(plan: String, dryRun: Bool) async throws -> EngineCall { open("protect_root_execute") }
    /// A file taken off the keep list. It has the type of the harmless reading of that list, so it is written down apart.
    func protectKeepRemove(_ entry: ProtectKeepEntry) async throws -> EngineCall {
        lock.withLock { keepRemoved.append(entry) }
        return open("protect_ignore")
    }
    // Network: one script each.
    func netSnapshot(names: Bool) async throws -> EngineCall { open("net_snapshot") }
    func netMap() async throws -> EngineCall { open("net_map") }
    // The agent log.
    func agentlogState() async throws -> AgentLogState { try await AgentLogReply.state(of: open("agentlog_state")) }
    func agentlogSet(on: Bool, keep: AgentLogKeep) async throws -> AgentLogState {
        try await AgentLogReply.state(of: open("agentlog_set"))
    }
    func agentlogClear() async throws -> AgentLogState { try await AgentLogReply.state(of: open("agentlog_clear")) }
    func agentlogActivity() async throws -> AgentLogActivity {
        try await AgentLogReply.activity(of: open("agentlog_activity"))
    }
    func agentlogWatch() async throws -> EngineCall { open("agentlog_watch") }
    // Sessions and one session: what was asked, so that a test can see that a filter reached the engine.
    private var runFilters: [AgentLogFilter] = []
    private var stepAsks: [AgentLogStepQuery] = []
    private var spanAsks: [AgentLogSpan?] = []
    private var stepIDs: [String] = []
    private var slowSessions: Set<String> = []
    private var waiting: [CheckedContinuation<Void, Never>] = []
    private var sessionAnswers: [String: [Step]] = [:]
    var runsAsked: [AgentLogFilter] { lock.withLock { runFilters } }
    var stepsAsked: [AgentLogStepQuery] { lock.withLock { stepAsks } }
    var spansAsked: [AgentLogSpan?] { lock.withLock { spanAsks } }
    var stepDetailsAsked: [String] { lock.withLock { stepIDs } }
    /// Answers of one kind for one session, instead of the plain script.
    func script(_ type: String, session: String, _ steps: [Step]) {
        lock.withLock { sessionAnswers[type + ":" + session] = steps }
    }
    /// Answers for this session wait until `release()`.
    func holdBack(session: String) { _ = lock.withLock { slowSessions.insert(session) } }
    var held_back: Int { lock.withLock { waiting.count } }
    func release() {
        let all = lock.withLock { () -> [CheckedContinuation<Void, Never>] in
            slowSessions = []
            defer { waiting = [] }
            return waiting
        }
        all.forEach { $0.resume() }
    }
    private func open(_ type: String, session: String) async -> EngineCall {
        let call = lock.withLock { sessionAnswers[type + ":" + session] }.map { steps -> EngineCall in
            lock.withLock { scripts[type + ":" + session] = steps }
            return open(type + ":" + session)
        } ?? open(type)
        if lock.withLock({ slowSessions.contains(session) }) {
            await withCheckedContinuation { (c: CheckedContinuation<Void, Never>) in
                // Looked at again under the same lock: a release in between would leave this one waiting for ever.
                let held = lock.withLock { () -> Bool in
                    guard slowSessions.contains(session) else { return false }
                    waiting.append(c)
                    return true
                }
                if !held { c.resume() }
            }
        }
        return call
    }
    private var listAsks: [(filter: AgentLogFilter, page: String)] = []
    private var exportAsks: [(filter: AgentLogFilter, format: String, path: String)] = []
    var listsAsked: [(filter: AgentLogFilter, page: String)] { lock.withLock { listAsks } }
    var exportsAsked: [(filter: AgentLogFilter, format: String, path: String)] { lock.withLock { exportAsks } }
    func agentlogList(_ filter: AgentLogFilter, limit: Int, page: String) async throws -> AgentLogList {
        lock.withLock { listAsks.append((filter, page)) }
        return try await AgentLogReply.list(of: open("agentlog_list"))
    }
    func agentlogExport(_ filter: AgentLogFilter, format: String, path: String) async throws -> AgentLogExported {
        lock.withLock { exportAsks.append((filter, format, path)) }
        return try await AgentLogReply.exported(of: open("agentlog_export"))
    }
    func agentlogRuns(_ filter: AgentLogFilter, limit: Int, page: String) async throws -> AgentLogSessions {
        lock.withLock { runFilters.append(filter) }
        return try await AgentLogReply.sessions(of: open("agentlog_runs"))
    }
    func agentlogSession(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogSessionInfo {
        lock.withLock { spanAsks.append(span) }
        return try await AgentLogReply.session(of: open("agentlog_session", session: session))
    }
    func agentlogLanes(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogLanes {
        try await AgentLogReply.lanes(of: open("agentlog_lanes", session: session))
    }
    func agentlogSteps(agent: String, session: String, query: AgentLogStepQuery) async throws -> AgentLogSteps {
        lock.withLock { stepAsks.append(query) }
        return try await AgentLogReply.steps(of: open("agentlog_steps", session: session))
    }
    func agentlogFiles(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogFiles {
        try await AgentLogReply.files(of: open("agentlog_files", session: session))
    }
    func agentlogPrograms(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogPrograms {
        try await AgentLogReply.programs(of: open("agentlog_programs", session: session))
    }
    /// Every Pause, Continue and Stop that was sent, as "pause s1".
    var controls: [String] { lock.withLock { controlAsks } }
    func agentlogControl(_ action: AgentControlAction, agent: String,
                         session: String) async throws -> AgentLogControlResult {
        lock.withLock { controlAsks.append("\(action.rawValue) \(session)") }
        return try await AgentLogReply.control(of: open("agentlog_" + action.rawValue))
    }
    func agentlogHeld() async throws -> AgentLogHeld { try await AgentLogReply.held(of: open("agentlog_held")) }
    func agentlogCuts() async throws -> AgentLogCuts { try await AgentLogReply.cuts(of: open("agentlog_cuts")) }
    struct HoldAsk: Equatable { var plan: String; var ids: [String]; var apply: Bool }
    private var holdSent: [HoldAsk] = []
    /// What every `agentlog_hold` carried.
    var holdAsks: [HoldAsk] { lock.withLock { holdSent } }
    func agentlogHoldList(agent: String, session: String) async throws -> AgentLogHoldList {
        try await AgentLogReply.holdList(of: open("agentlog_hold_list"))
    }
    func agentlogHold(plan: String, ids: [String], apply: Bool) async throws -> AgentLogHoldResult {
        lock.withLock { holdSent.append(HoldAsk(plan: plan, ids: ids, apply: apply)) }
        return try await AgentLogReply.hold(of: open("agentlog_hold"))
    }
    func agentlogContext(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogContext {
        try await AgentLogReply.context(of: open("agentlog_context", session: session))
    }
    func agentlogStep(agent: String, session: String, id: String) async throws -> AgentLogStepDetail {
        lock.withLock { stepIDs.append(id) }
        return try await AgentLogReply.step(of: open("agentlog_step", session: session))
    }
    func netLive(after: Int) async throws -> NetLiveEvent { try await NetHistoryReply.live(of: open("net_live")) }
    func netHistory(app: String, before: String, limit: Int) async throws -> NetHistoryEvent {
        try await NetHistoryReply.history(of: open("net_history"))
    }
    func netHistoryClear() async throws -> NetLiveEvent { try await NetHistoryReply.live(of: open("net_history_clear")) }
    func netHistoryRecord(_ on: Bool) async throws -> NetLiveEvent {
        try await NetHistoryReply.live(of: open("net_history_record"))
    }
    // The firewall: one script per request type.
    func firewallState() async throws -> FwState { try await FirewallReply.state(of: open("fw_list")) }
    func firewallAsks() async throws -> FwAsksEvent { try await FirewallReply.asks(of: open("fw_asks")) }
    func firewallAdd(_ rule: FwNewRule) async throws -> FwState { try await FirewallReply.state(of: open("fw_change")) }
    func firewallRemove(id: String) async throws -> FwState { try await FirewallReply.state(of: open("fw_change")) }
    func firewallEnable(_ on: Bool) async throws -> FwState { try await FirewallReply.state(of: open("fw_enable")) }
    func firewallList(_ list: String, on: Bool) async throws -> FwState { try await FirewallReply.state(of: open("fw_lists")) }
    func firewallListImport(path: String, name: String, action: String) async throws -> FwState {
        try await FirewallReply.state(of: open("fw_list_import"))
    }
    func firewallListRemove(id: String) async throws -> FwState { try await FirewallReply.state(of: open("fw_list_remove")) }
    func firewallListExport(id: String, path: String) async throws -> FwExported {
        try await FirewallReply.exported(of: open("fw_list_export"))
    }
    func firewallListSearch(id: String, query: String, offset: Int) async throws -> FwListFound {
        try await FirewallReply.found(of: open("fw_list_search"))
    }
    func firewallCategory(_ category: String, on: Bool) async throws -> FwState {
        try await FirewallReply.state(of: open("fw_category"))
    }
    func firewallLog(filter: String, before: String, limit: Int) async throws -> FwLogPage {
        try await FirewallReply.log(of: open("fw_log"))
    }
    func firewallRuleSet(id: String, on: Bool) async throws -> FwState { try await FirewallReply.state(of: open("fw_rule_set")) }
    func geoSearch(query: String, limit: Int) async throws -> GeoPlacesPage {
        try await FirewallReply.places(of: open("geo_search"))
    }
    func netShapes(codes: [String]) async throws -> NetShapesPage { try await FirewallReply.shapes(of: open("net_shapes")) }
    func recentLog() async -> [String] { log }
    func stop() async {}
    func restart() async {}
}

/// Developer mode on, kept in memory: the pictures and clicks that expect Dry run to start on use it.
/// Nothing here reads the real user defaults.
@MainActor
func uiDevPrefs() -> Preferences {
    Preferences(store: MemoryPreferenceStore([Preferences.developerModeKey: true]))
}

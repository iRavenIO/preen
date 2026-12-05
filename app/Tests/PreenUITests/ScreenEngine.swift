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
    struct Executed: Equatable { var dryRun: Bool; var removal: Removal; var confirmedPermanent: Int? }
    private var plans: [Removal] = []
    private var planAsks: [(items: [String], confirmed: [String: Bool])] = []
    private var executes: [Executed] = []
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
    func plan(session: String, items: [String], confirmed: [String: Bool], removal: Removal) async throws -> EngineCall {
        lock.withLock { plans.append(removal); planAsks.append((items, confirmed)) }
        return open("plan")
    }
    func execute(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?) async throws -> EngineCall {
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
    func startup() async throws -> EngineCall { open("startup") }
    func startupChange(snapshot: String, row: String, action: StartupAction, dryRun: Bool) async throws -> EngineCall { open("startup_change") }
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
                      startup: OverviewStartupRequest?) async throws -> EngineCall {
        lock.withLock { overviewPlans.append((items, confirmed, startup)) }
        return open("overview_plan")
    }
    func executeOverview(plan: String, dryRun: Bool, startupCount: Int?) async throws -> EngineCall {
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
                  quitApps: [String], settingsApps: [String]) async throws -> EngineCall {
        lock.withLock { plans.append(removal); planAsks.append((items, confirmed)); appPlanAsks.append(AppsAsk(quitApps: quitApps, settingsApps: settingsApps)) }
        return open("plan")
    }
    func executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                     quitApps: [String], settingsApps: [String]) async throws -> EngineCall {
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
    func protectKeepList() async throws -> EngineCall { open("protect_ignore") }
    func protectRootPlan(picks: [String]) async throws -> EngineCall { open("protect_root_plan") }
    func protectRootExecute(plan: String, dryRun: Bool) async throws -> EngineCall { open("protect_root_execute") }
    func protectKeepRemove(_ entry: ProtectKeepEntry) async throws -> EngineCall { open("protect_ignore") }
    // Network: one script each.
    func netSnapshot(names: Bool) async throws -> EngineCall { open("net_snapshot") }
    func netMap() async throws -> EngineCall { open("net_map") }
    func netLive(after: Int) async throws -> NetLiveEvent { try await NetHistoryReply.live(of: open("net_live")) }
    func netHistory(app: String, before: String, limit: Int) async throws -> NetHistoryEvent {
        try await NetHistoryReply.history(of: open("net_history"))
    }
    func netHistoryClear() async throws -> NetLiveEvent { try await NetHistoryReply.live(of: open("net_history_clear")) }
    // The firewall: one script per request type.
    func firewallState() async throws -> FwState { try await FirewallReply.state(of: open("fw_list")) }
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

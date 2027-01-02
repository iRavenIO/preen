import Foundation

/// What the screen models need from the engine. EngineClient is the real one;
/// tests use a scripted stand-in.
public protocol EngineService: Sendable {
    var exits: AsyncStream<EngineExit> { get }
    func hello() async throws -> HelloEvent
    func scan(modules: [String]) async throws -> EngineCall
    /// `quitOwners` names the open apps the person agreed to have quit and opened again. `execute` restates it.
    func plan(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
              quitOwners: [String]) async throws -> EngineCall
    func execute(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                 quitOwners: [String]) async throws -> EngineCall
    func ignore(_ op: IgnoreOp, module: String, path: String?) async throws -> EngineCall
    func roots(_ op: RootsOp, module: String, path: String?) async throws -> EngineCall
    func status() async throws -> EngineCall
    /// The names of the apps opened again after an earlier clean that did not get to it.
    func reopenOwed() async throws -> [String]
    func memory() async throws -> EngineCall
    func quit(snapshot: String, row: String, force: Bool) async throws -> EngineCall
    func free() async throws -> EngineCall
    func startup() async throws -> EngineCall
    func startupChange(snapshot: String, row: String, action: StartupAction, dryRun: Bool) async throws -> EngineCall
    func cancel(_ requestID: String) async throws
    func recentLog() async -> [String]
    func stop() async
    /// Makes the client ready for a new engine process. The next `hello()` starts it.
    func restart() async
    /// The Overview requests. Only an engine that offers the `overview`
    /// capability takes them; the real client refuses them otherwise. Every
    /// stand-in implements them: there is no default.
    func scanOverview(skip: [String]) async throws -> EngineCall
    /// The Overview scan with `only` and `base` (`overview-only`). With either one empty it is the full scan.
    func scanOverview(skip: [String], only: [String], base: String) async throws -> EngineCall
    func cancel(_ requestID: String, step: String) async throws
    /// `quitOwners` names the open apps the person agreed to have quit and opened again. `executeOverview` restates it.
    func planOverview(session: String, items: [String], confirmed: [String: Bool],
                      startup: OverviewStartupRequest?, quitOwners: [String]) async throws -> EngineCall
    func executeOverview(plan: String, dryRun: Bool, startupCount: Int?, quitOwners: [String]) async throws -> EngineCall
    /// The quit to uninstall and the permissions. Only an engine that lists the
    /// capabilities takes them; the real client refuses them otherwise. A
    /// stand-in that does not implement them refuses too.
    func planApps(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
                  quitApps: [String], settingsApps: [String], quitOwners: [String]) async throws -> EngineCall
    func executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                     quitApps: [String], settingsApps: [String], quitOwners: [String]) async throws -> EngineCall
    func quitDecision(plan: String, appKey: String, pending: Int, decision: QuitAnswer) async throws -> EngineCall
    func permissions() async throws -> EngineCall
    func permissionsReset(snapshot: String, app: String, services: [String], dryRun: Bool) async throws -> EngineCall
    /// The Files module's scan and plan. Only an engine that lists the module takes
    /// them; a stand-in that does not implement them refuses.
    func scanFiles(folder: String?, minSize: Int64, recentDays: Int, duplicates: Bool, sizes: Bool) async throws -> EngineCall
    func planFiles(session: String, items: [String], confirmed: [String: Bool], confirmedCount: Int?) async throws -> EngineCall
    /// Similar photos. Only an engine that lists `similar-photos` takes them; a stand-in that does not refuses.
    func scanImages(folder: String?, minSize: Int64, recentDays: Int) async throws -> EngineCall
    func planSimilar(session: String, groups: [SimilarGroup], confirmed: [String: Bool],
                     confirmedCount: Int?) async throws -> EngineCall
    /// Puts back an item the root helper moved. Only an engine that lists `root-helper` takes it.
    func rootRestore(record: String, dryRun: Bool) async throws -> EngineCall
    /// Resets the background items list. Only an engine that offers it takes it; a stand-in that does not refuses.
    func startupReset(dryRun: Bool) async throws -> EngineCall
    /// The menu bar panel's figures. Only an engine that lists `vitals` takes it; a stand-in that does not refuses.
    func vitals(trash: Bool) async throws -> EngineCall
    /// The Protection requests. Only an engine that lists `protect` takes them; a stand-in that does not refuses.
    func protectScan() async throws -> EngineCall
    func protectPlan(scan: String, picks: [String], keeps: [String], deletePermanently: Bool) async throws -> EngineCall
    func protectExecute(plan: String, dryRun: Bool, confirmedCount: Int?) async throws -> EngineCall
    func protectKeepList() async throws -> EngineCall
    func protectRootPlan(picks: [String]) async throws -> EngineCall
    func protectFile(path: String) async throws -> EngineCall
    func protectCheck(path: String) async throws -> EngineCall
    func protectRootPlan(finding: String) async throws -> EngineCall
    func protectRootExecute(plan: String, dryRun: Bool) async throws -> EngineCall
    func protectKeepRemove(_ entry: ProtectKeepEntry) async throws -> EngineCall
    /// The quarantine list and a put back. `root` asks the helper's quarantine. Ids only, never a path.
    func protectQuarantine(root: Bool) async throws -> EngineCall
    /// The check of agent files. Only an engine that lists `agents` takes them; a stand-in that does not refuses.
    func agentsScan(projects: [String]) async throws -> EngineCall
    func agentsIgnore(_ action: AgentsIgnoreAction, entry: AgentsKeepEntry?) async throws -> EngineCall
    func agentsPlan(path: String, sha256: String) async throws -> EngineCall
    func agentsExecute(plan: String, dryRun: Bool) async throws -> EngineCall
    func agentsText(path: String, sha256: String) async throws -> EngineCall
    /// The remembered Wi-Fi networks. Forgetting goes to the root helper; the caller proves the person first.
    func wifiList() async throws -> EngineCall
    func wifiForget(ids: [String]) async throws -> EngineCall
    func extensionsList() async throws -> EngineCall
    func extensionSet(item: String, on: Bool) async throws -> EngineCall
    func updatesCheck() async throws -> EngineCall
    func selfCheck() async throws -> EngineCall
    func selfFetch(newVersion: String) async throws -> EngineCall
    func updateInstall(id: String, newVersion: String, onlyClosed: Bool) async throws -> EngineCall
    func maintenanceState() async throws -> EngineCall
    func maintenanceRun(task: MaintenanceTask) async throws -> EngineCall
    func snapshotsDelete(ids: [String]) async throws -> EngineCall
    func protectRestore(record: String, dryRun: Bool, root: Bool) async throws -> EngineCall
    /// The Network screen's requests. Only an engine that lists `network` takes them; a stand-in that does not refuses.
    /// `names` asks the helper to read the names of the sites apps connect to (the "Show host names" setting).
    func netSnapshot(names: Bool) async throws -> EngineCall
    func netMap() async throws -> EngineCall
    /// The network history's requests. Only an engine that lists `network-history` takes them; a stand-in that does
    /// not refuses. Each answers with its one event, or throws the engine's error.
    func netLive(after: Int) async throws -> NetLiveEvent
    func netHistory(app: String, before: String, limit: Int) async throws -> NetHistoryEvent
    func netHistoryClear() async throws -> NetLiveEvent
    /// The agent log. Only an engine that lists `agentlog` takes them; a stand-in that does not refuses.
    func agentlogState() async throws -> AgentLogState
    func agentlogSet(on: Bool, keep: AgentLogKeep) async throws -> AgentLogState
    func agentlogClear() async throws -> AgentLogState
    func agentlogList(_ filter: AgentLogFilter, limit: Int, page: String) async throws -> AgentLogList
    func agentlogEntries(session: String, action: String, agent: String, limit: Int,
                         page: String) async throws -> AgentLogEntries
    func agentlogSessions(_ filter: AgentLogFilter) async throws -> AgentLogSessions
    func agentlogActivity() async throws -> AgentLogActivity
    func agentlogExport(_ filter: AgentLogFilter, format: String, path: String) async throws -> AgentLogExported
    /// The call stays open until it is cancelled or the engine ends.
    func agentlogWatch() async throws -> EngineCall
    func agentlogRuns(_ filter: AgentLogFilter, limit: Int, page: String) async throws -> AgentLogSessions
    func agentlogSession(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogSessionInfo
    func agentlogLanes(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogLanes
    func agentlogSteps(agent: String, session: String, query: AgentLogStepQuery) async throws -> AgentLogSteps
    func agentlogStep(agent: String, session: String, id: String) async throws -> AgentLogStepDetail
    func agentlogFiles(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogFiles
    func agentlogContext(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogContext
    func agentlogPrograms(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogPrograms
    /// Pause, Continue or Stop of one session. An agent and a session and nothing else: the engine finds the programs.
    func agentlogControl(_ action: AgentControlAction, agent: String, session: String) async throws -> AgentLogControlResult
    func agentlogHeld() async throws -> AgentLogHeld
    /// Says whether the page Activity is in front of the person. A yes holds for 30 seconds.
    func agentWatchLooking(_ looking: Bool) async throws
    /// The sessions whose network is cut. Cutting is `agentlogControl` with `.cut`.
    func agentlogCuts() async throws -> AgentLogCuts
    /// The files of one session that can be held, and holding the picked ones by their ids.
    func agentlogHoldList(agent: String, session: String) async throws -> AgentLogHoldList
    func agentlogHold(plan: String, ids: [String], apply: Bool) async throws -> AgentLogHoldResult
    func netHistoryRecord(_ on: Bool) async throws -> NetLiveEvent
    /// The firewall's requests. Only an engine that lists `firewall` takes them; a stand-in that does not refuses.
    /// Each answers with the firewall's whole state, or throws the engine's error.
    func firewallState() async throws -> FwState
    func firewallAdd(_ rule: FwNewRule) async throws -> FwState
    func firewallRemove(id: String) async throws -> FwState
    func firewallEnable(_ on: Bool) async throws -> FwState
    func firewallList(_ list: String, on: Bool) async throws -> FwState
    /// The list requests. Only an engine that lists `firewall-lists` takes them; a stand-in that does not refuses.
    func firewallListImport(path: String, name: String, action: String) async throws -> FwState
    func firewallListRemove(id: String) async throws -> FwState
    func firewallListExport(id: String, path: String) async throws -> FwExported
    /// The names of one list that hold `query`, from the match at `offset` on. Reads only.
    func firewallListSearch(id: String, query: String, offset: Int) async throws -> FwListFound
    func firewallCategory(_ category: String, on: Bool) async throws -> FwState
    func firewallLog(filter: String, before: String, limit: Int) async throws -> FwLogPage
    /// The place requests. Only an engine that lists `geo-places` takes them; a stand-in that does not refuses.
    func firewallRuleSet(id: String, on: Bool) async throws -> FwState
    func geoSearch(query: String, limit: Int) async throws -> GeoPlacesPage
    func netShapes(codes: [String]) async throws -> NetShapesPage
    /// Strict mode. A stand-in without it refuses.
    func firewallStrict(_ on: Bool) async throws -> FwState
    func firewallAsks() async throws -> FwAsksEvent
    func firewallAnswer(question: UInt64, allow: Bool) async throws
}

extension EngineService {
    private var unsupported: EngineError { .engine(code: "unsupported", message: "This engine does not offer this.") }
    public func planApps(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
                         quitApps: [String], settingsApps: [String], quitOwners: [String]) async throws -> EngineCall { throw unsupported }
    public func executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                            quitApps: [String], settingsApps: [String], quitOwners: [String]) async throws -> EngineCall { throw unsupported }
    /// The requests without open apps to quit.
    public func planOverview(session: String, items: [String], confirmed: [String: Bool],
                             startup: OverviewStartupRequest?) async throws -> EngineCall {
        try await planOverview(session: session, items: items, confirmed: confirmed, startup: startup, quitOwners: [])
    }
    public func executeOverview(plan: String, dryRun: Bool, startupCount: Int?) async throws -> EngineCall {
        try await executeOverview(plan: plan, dryRun: dryRun, startupCount: startupCount, quitOwners: [])
    }
    public func plan(session: String, items: [String], confirmed: [String: Bool], removal: Removal) async throws -> EngineCall {
        try await plan(session: session, items: items, confirmed: confirmed, removal: removal, quitOwners: [])
    }
    public func execute(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?) async throws -> EngineCall {
        try await execute(plan: plan, dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent, quitOwners: [])
    }
    public func planApps(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
                         quitApps: [String], settingsApps: [String]) async throws -> EngineCall {
        try await planApps(session: session, items: items, confirmed: confirmed, removal: removal,
                           quitApps: quitApps, settingsApps: settingsApps, quitOwners: [])
    }
    public func executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                            quitApps: [String], settingsApps: [String]) async throws -> EngineCall {
        try await executeApps(plan: plan, dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent,
                              quitApps: quitApps, settingsApps: settingsApps, quitOwners: [])
    }
    public func quitDecision(plan: String, appKey: String, pending: Int, decision: QuitAnswer) async throws -> EngineCall { throw unsupported }
    public func permissions() async throws -> EngineCall { throw unsupported }
    public func agentsScan(projects: [String]) async throws -> EngineCall { throw unsupported }
    public func agentsIgnore(_ action: AgentsIgnoreAction, entry: AgentsKeepEntry?) async throws -> EngineCall { throw unsupported }
    public func agentsPlan(path: String, sha256: String) async throws -> EngineCall { throw unsupported }
    public func agentsExecute(plan: String, dryRun: Bool) async throws -> EngineCall { throw unsupported }
    public func agentsText(path: String, sha256: String) async throws -> EngineCall { throw unsupported }
    public func wifiList() async throws -> EngineCall { throw unsupported }
    public func wifiForget(ids: [String]) async throws -> EngineCall { throw unsupported }
    public func extensionsList() async throws -> EngineCall { throw unsupported }
    public func extensionSet(item: String, on: Bool) async throws -> EngineCall { throw unsupported }
    public func updatesCheck() async throws -> EngineCall { throw unsupported }
    public func selfCheck() async throws -> EngineCall { throw unsupported }
    public func selfFetch(newVersion: String) async throws -> EngineCall { throw unsupported }
    public func updateInstall(id: String, newVersion: String, onlyClosed: Bool) async throws -> EngineCall { throw unsupported }
    public func maintenanceState() async throws -> EngineCall { throw unsupported }
    public func maintenanceRun(task: MaintenanceTask) async throws -> EngineCall { throw unsupported }
    public func snapshotsDelete(ids: [String]) async throws -> EngineCall { throw unsupported }
    public func permissionsReset(snapshot: String, app: String, services: [String], dryRun: Bool) async throws -> EngineCall { throw unsupported }
    public func scanFiles(folder: String?, minSize: Int64, recentDays: Int, duplicates: Bool, sizes: Bool) async throws -> EngineCall { throw unsupported }
    public func planFiles(session: String, items: [String], confirmed: [String: Bool], confirmedCount: Int?) async throws -> EngineCall { throw unsupported }
    public func scanImages(folder: String?, minSize: Int64, recentDays: Int) async throws -> EngineCall { throw unsupported }
    public func planSimilar(session: String, groups: [SimilarGroup], confirmed: [String: Bool],
                            confirmedCount: Int?) async throws -> EngineCall { throw unsupported }
    public func rootRestore(record: String, dryRun: Bool) async throws -> EngineCall { throw unsupported }
    public func startupReset(dryRun: Bool) async throws -> EngineCall { throw unsupported }
    public func vitals(trash: Bool) async throws -> EngineCall { throw unsupported }
    public func protectScan() async throws -> EngineCall { throw unsupported }
    public func protectPlan(scan: String, picks: [String], keeps: [String], deletePermanently: Bool) async throws -> EngineCall { throw unsupported }
    public func protectExecute(plan: String, dryRun: Bool, confirmedCount: Int?) async throws -> EngineCall { throw unsupported }
    public func protectKeepList() async throws -> EngineCall { throw unsupported }
    public func protectRootPlan(picks: [String]) async throws -> EngineCall { throw unsupported }
    public func protectFile(path: String) async throws -> EngineCall { throw unsupported }
    public func protectCheck(path: String) async throws -> EngineCall { throw unsupported }
    public func protectRootPlan(finding: String) async throws -> EngineCall { throw unsupported }
    public func protectRootExecute(plan: String, dryRun: Bool) async throws -> EngineCall { throw unsupported }
    public func protectKeepRemove(_ entry: ProtectKeepEntry) async throws -> EngineCall { throw unsupported }
    public func protectQuarantine(root: Bool) async throws -> EngineCall { throw unsupported }
    public func protectRestore(record: String, dryRun: Bool, root: Bool) async throws -> EngineCall { throw unsupported }
    public func netSnapshot(names: Bool) async throws -> EngineCall { throw unsupported }
    public func netMap() async throws -> EngineCall { throw unsupported }
    public func netLive(after: Int) async throws -> NetLiveEvent { throw unsupported }
    public func netHistory(app: String, before: String, limit: Int) async throws -> NetHistoryEvent { throw unsupported }
    public func netHistoryClear() async throws -> NetLiveEvent { throw unsupported }
    public func agentlogState() async throws -> AgentLogState { throw unsupported }
    public func agentlogSet(on: Bool, keep: AgentLogKeep) async throws -> AgentLogState { throw unsupported }
    public func agentlogClear() async throws -> AgentLogState { throw unsupported }
    public func agentlogList(_ filter: AgentLogFilter, limit: Int, page: String) async throws -> AgentLogList { throw unsupported }
    public func agentlogEntries(session: String, action: String, agent: String, limit: Int,
                                page: String) async throws -> AgentLogEntries { throw unsupported }
    public func agentlogSessions(_ filter: AgentLogFilter) async throws -> AgentLogSessions { throw unsupported }
    public func agentlogActivity() async throws -> AgentLogActivity { throw unsupported }
    public func agentlogExport(_ filter: AgentLogFilter, format: String, path: String) async throws -> AgentLogExported {
        throw unsupported
    }
    public func agentlogWatch() async throws -> EngineCall { throw unsupported }
    public func agentlogRuns(_ filter: AgentLogFilter, limit: Int, page: String) async throws -> AgentLogSessions { throw unsupported }
    public func agentlogSession(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogSessionInfo { throw unsupported }
    public func agentlogLanes(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogLanes { throw unsupported }
    public func agentlogSteps(agent: String, session: String, query: AgentLogStepQuery) async throws -> AgentLogSteps { throw unsupported }
    public func agentlogFiles(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogFiles { throw unsupported }
    public func agentlogContext(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogContext { throw unsupported }
    public func agentlogPrograms(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogPrograms { throw unsupported }
    public func agentlogControl(_ action: AgentControlAction, agent: String,
                                session: String) async throws -> AgentLogControlResult { throw unsupported }
    public func agentlogHeld() async throws -> AgentLogHeld { throw unsupported }
    public func agentWatchLooking(_ looking: Bool) async throws { throw unsupported }
    public func agentlogCuts() async throws -> AgentLogCuts { throw unsupported }
    public func agentlogHoldList(agent: String, session: String) async throws -> AgentLogHoldList { throw unsupported }
    public func agentlogHold(plan: String, ids: [String], apply: Bool) async throws -> AgentLogHoldResult { throw unsupported }
    public func agentlogStep(agent: String, session: String, id: String) async throws -> AgentLogStepDetail { throw unsupported }
    public func netHistoryRecord(_ on: Bool) async throws -> NetLiveEvent { throw unsupported }
    public func firewallState() async throws -> FwState { throw unsupported }
    public func firewallAdd(_ rule: FwNewRule) async throws -> FwState { throw unsupported }
    public func firewallRemove(id: String) async throws -> FwState { throw unsupported }
    public func firewallEnable(_ on: Bool) async throws -> FwState { throw unsupported }
    public func firewallList(_ list: String, on: Bool) async throws -> FwState { throw unsupported }
    public func firewallListImport(path: String, name: String, action: String) async throws -> FwState { throw unsupported }
    public func firewallListRemove(id: String) async throws -> FwState { throw unsupported }
    public func firewallListExport(id: String, path: String) async throws -> FwExported { throw unsupported }
    public func firewallListSearch(id: String, query: String, offset: Int) async throws -> FwListFound { throw unsupported }
    public func firewallCategory(_ category: String, on: Bool) async throws -> FwState { throw unsupported }
    public func firewallLog(filter: String, before: String, limit: Int) async throws -> FwLogPage { throw unsupported }
    public func firewallRuleSet(id: String, on: Bool) async throws -> FwState { throw unsupported }
    public func firewallStrict(_ on: Bool) async throws -> FwState { throw unsupported }
    public func firewallAsks() async throws -> FwAsksEvent { throw unsupported }
    public func firewallAnswer(question: UInt64, allow: Bool) async throws { throw unsupported }
    public func geoSearch(query: String, limit: Int) async throws -> GeoPlacesPage { throw unsupported }
    public func netShapes(codes: [String]) async throws -> NetShapesPage { throw unsupported }
}

extension EngineClient: EngineService {}

extension EngineService {
    public func reopenOwed() async throws -> [String] { [] }
}

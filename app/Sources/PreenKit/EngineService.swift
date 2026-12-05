import Foundation

/// What the screen models need from the engine. EngineClient is the real one;
/// tests use a scripted stand-in.
public protocol EngineService: Sendable {
    var exits: AsyncStream<EngineExit> { get }
    func hello() async throws -> HelloEvent
    func scan(modules: [String]) async throws -> EngineCall
    func plan(session: String, items: [String], confirmed: [String: Bool], removal: Removal) async throws -> EngineCall
    func execute(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?) async throws -> EngineCall
    func ignore(_ op: IgnoreOp, module: String, path: String?) async throws -> EngineCall
    func roots(_ op: RootsOp, module: String, path: String?) async throws -> EngineCall
    func status() async throws -> EngineCall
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
    func planOverview(session: String, items: [String], confirmed: [String: Bool],
                      startup: OverviewStartupRequest?) async throws -> EngineCall
    func executeOverview(plan: String, dryRun: Bool, startupCount: Int?) async throws -> EngineCall
    /// The quit to uninstall and the permissions. Only an engine that lists the
    /// capabilities takes them; the real client refuses them otherwise. A
    /// stand-in that does not implement them refuses too.
    func planApps(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
                  quitApps: [String], settingsApps: [String]) async throws -> EngineCall
    func executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                     quitApps: [String], settingsApps: [String]) async throws -> EngineCall
    func quitDecision(plan: String, appKey: String, pending: Int, decision: QuitAnswer) async throws -> EngineCall
    func permissions() async throws -> EngineCall
    func permissionsReset(snapshot: String, app: String, services: [String], dryRun: Bool) async throws -> EngineCall
    /// The Files module's scan and plan. Only an engine that lists the module takes
    /// them; a stand-in that does not implement them refuses.
    func scanFiles(folder: String?, minSize: Int64, recentDays: Int, duplicates: Bool, sizes: Bool) async throws -> EngineCall
    func planFiles(session: String, items: [String], confirmed: [String: Bool], confirmedCount: Int?) async throws -> EngineCall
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
    func protectRootExecute(plan: String, dryRun: Bool) async throws -> EngineCall
    func protectKeepRemove(_ entry: ProtectKeepEntry) async throws -> EngineCall
    /// The Network screen's requests. Only an engine that lists `network` takes them; a stand-in that does not refuses.
    /// `names` asks the helper to read the names of the sites apps connect to (the "Show host names" setting).
    func netSnapshot(names: Bool) async throws -> EngineCall
    func netMap() async throws -> EngineCall
    /// The network history's requests. Only an engine that lists `network-history` takes them; a stand-in that does
    /// not refuses. Each answers with its one event, or throws the engine's error.
    func netLive(after: Int) async throws -> NetLiveEvent
    func netHistory(app: String, before: String, limit: Int) async throws -> NetHistoryEvent
    func netHistoryClear() async throws -> NetLiveEvent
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
    /// The names of one list that hold `query`, from the match at `offset` on (design 22, 23). Reads only.
    func firewallListSearch(id: String, query: String, offset: Int) async throws -> FwListFound
    func firewallCategory(_ category: String, on: Bool) async throws -> FwState
    func firewallLog(filter: String, before: String, limit: Int) async throws -> FwLogPage
    /// The place requests. Only an engine that lists `geo-places` takes them; a stand-in that does not refuses.
    func firewallRuleSet(id: String, on: Bool) async throws -> FwState
    func geoSearch(query: String, limit: Int) async throws -> GeoPlacesPage
    func netShapes(codes: [String]) async throws -> NetShapesPage
}

extension EngineService {
    private var unsupported: EngineError { .engine(code: "unsupported", message: "This engine does not offer this.") }
    public func planApps(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
                         quitApps: [String], settingsApps: [String]) async throws -> EngineCall { throw unsupported }
    public func executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                            quitApps: [String], settingsApps: [String]) async throws -> EngineCall { throw unsupported }
    public func quitDecision(plan: String, appKey: String, pending: Int, decision: QuitAnswer) async throws -> EngineCall { throw unsupported }
    public func permissions() async throws -> EngineCall { throw unsupported }
    public func permissionsReset(snapshot: String, app: String, services: [String], dryRun: Bool) async throws -> EngineCall { throw unsupported }
    public func scanFiles(folder: String?, minSize: Int64, recentDays: Int, duplicates: Bool, sizes: Bool) async throws -> EngineCall { throw unsupported }
    public func planFiles(session: String, items: [String], confirmed: [String: Bool], confirmedCount: Int?) async throws -> EngineCall { throw unsupported }
    public func rootRestore(record: String, dryRun: Bool) async throws -> EngineCall { throw unsupported }
    public func startupReset(dryRun: Bool) async throws -> EngineCall { throw unsupported }
    public func vitals(trash: Bool) async throws -> EngineCall { throw unsupported }
    public func protectScan() async throws -> EngineCall { throw unsupported }
    public func protectPlan(scan: String, picks: [String], keeps: [String], deletePermanently: Bool) async throws -> EngineCall { throw unsupported }
    public func protectExecute(plan: String, dryRun: Bool, confirmedCount: Int?) async throws -> EngineCall { throw unsupported }
    public func protectKeepList() async throws -> EngineCall { throw unsupported }
    public func protectRootPlan(picks: [String]) async throws -> EngineCall { throw unsupported }
    public func protectRootExecute(plan: String, dryRun: Bool) async throws -> EngineCall { throw unsupported }
    public func protectKeepRemove(_ entry: ProtectKeepEntry) async throws -> EngineCall { throw unsupported }
    public func netSnapshot(names: Bool) async throws -> EngineCall { throw unsupported }
    public func netMap() async throws -> EngineCall { throw unsupported }
    public func netLive(after: Int) async throws -> NetLiveEvent { throw unsupported }
    public func netHistory(app: String, before: String, limit: Int) async throws -> NetHistoryEvent { throw unsupported }
    public func netHistoryClear() async throws -> NetLiveEvent { throw unsupported }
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
    public func geoSearch(query: String, limit: Int) async throws -> GeoPlacesPage { throw unsupported }
    public func netShapes(codes: [String]) async throws -> NetShapesPage { throw unsupported }
}

extension EngineClient: EngineService {}

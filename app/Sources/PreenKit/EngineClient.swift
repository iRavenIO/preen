import Foundation

/// How the engine process ended.
public struct EngineExit: Sendable, Equatable {
    public var status: Int32
    /// True when the process was ended by a signal.
    public var bySignal: Bool
    /// True when the client asked for the stop (stop() was called).
    public var requested: Bool
    public init(status: Int32, bySignal: Bool = false, requested: Bool = false) {
        self.status = status; self.bySignal = bySignal; self.requested = requested
    }
}

public enum EngineError: Error, Sendable, Equatable {
    case launchFailed(String)
    case notStarted
    case alreadyStarted
    /// A call other than hello() was made before hello() succeeded.
    case helloRequired
    case protocolMismatch(app: Int, engine: Int?)
    /// The engine answered a request with an error event.
    case engine(code: String, message: String)
    case engineExited(EngineExit)
    case writeFailed(String)
    /// A line of a known shape that could not be decoded.
    case badEvent(String)
}

/// One request in flight: its id (for cancel) and its events.
public struct EngineCall: Sendable {
    public let id: String
    public let events: AsyncThrowingStream<EngineEvent, Error>
    public init(id: String, events: AsyncThrowingStream<EngineEvent, Error>) {
        self.id = id; self.events = events
    }
}

/// Talks to one `preen serve` process. The only process this client ever
/// starts is the engine, from the URL it is given.
public actor EngineClient {
    public static let logCapacity = 500
    /// The longest line the client takes from the engine. A longer one is dropped.
    public static let maxLineBytes = 8 << 20

    /// Reported once for each process, when it ends for any reason. A restart
    /// gives a new stream; read it again after `restart()`.
    public nonisolated var exits: AsyncStream<EngineExit> { exitBox.stream }
    /// The calls the engine asks the app to carry to the root helper. A restart gives
    /// a new stream; read it again after `restart()`.
    public nonisolated var rootCalls: AsyncStream<RootCall> { rootCallBox.stream }
    /// Every stderr line of the engine as it arrives.
    public nonisolated var logLines: AsyncStream<String> { logBox.stream }

    private let executable: URL
    private let grace: Duration
    /// How long after SIGTERM before SIGKILL, and how long the pipes get after the process has ended.
    static let killAfter: Duration = .seconds(3)
    static let pipeGrace: Duration = .seconds(2)
    /// Requests that change the Mac and have no last answer yet: an engine with one is never killed.
    private var changing: Set<String> = []
    /// The ids of open `agentlog_watch` calls, which only an error ends.
    private var watches: Set<String> = []
    private var leftToFinish = false
    private let lineLimit: Int
    private nonisolated let exitBox = StreamBox<EngineExit>(policy: .bufferingNewest(1))
    private nonisolated let logBox = StreamBox<String>(policy: .bufferingNewest(200))
    private nonisolated let rootCallBox = StreamBox<RootCall>(policy: .unbounded)
    private var exitContinuation: AsyncStream<EngineExit>.Continuation { exitBox.continuation }
    private var logContinuation: AsyncStream<String>.Continuation { logBox.continuation }

    private var process: Process?
    private var stdin: FileHandle?
    private var monitor: Task<Void, Never>?
    private var killer: Task<Void, Never>?
    private var streams: [String: AsyncThrowingStream<EngineEvent, Error>.Continuation] = [:]
    private var counter = 0
    private var helloInfo: HelloEvent?
    private var helloPending = false
    private var stopRequested = false
    private var exited: EngineExit?
    private var exitWaiters: [CheckedContinuation<Void, Never>] = []
    private var ring: [String] = []

    /// - Parameters:
    ///   - executable: the engine binary. In the app this is `PreenKit.engineURL()`.
    ///   - grace: how long stop() waits after closing stdin before it terminates the engine.
    ///   - lineLimit: the longest line taken from the engine, in bytes.
    public init(executable: URL, grace: Duration = .seconds(10), lineLimit: Int = EngineClient.maxLineBytes) {
        self.executable = executable
        self.grace = grace
        self.lineLimit = lineLimit
    }

    /// The environment the engine gets: nothing but these keys.
    public static func minimalEnvironment(from env: [String: String] = ProcessInfo.processInfo.environment) -> [String: String] {
        var out = ["PATH": "/usr/bin:/bin", "LANG": "C"]
        for key in ["HOME", "USER", "LOGNAME", "TMPDIR"] {
            if let v = env[key] { out[key] = v }
        }
        return out
    }

    // MARK: Public calls

    /// The last stderr lines of the engine, oldest first.
    public func recentLog() -> [String] { ring }

    public var exitStatus: EngineExit? { exited }

    /// Starts the engine if needed, sends hello and checks the protocol.
    /// Nothing else is allowed before this succeeds. A mismatch stops the engine.
    public func hello() async throws -> HelloEvent {
        if let info = helloInfo { return info }
        if helloPending { throw EngineError.alreadyStarted }
        helloPending = true
        defer { helloPending = false }
        if process == nil { try start() }
        let call = try open(.hello(protocolVersion: appProtocolVersion))
        do {
            for try await ev in call.events {
                switch ev {
                case .hello(let h):
                    guard h.protocolVersion == appProtocolVersion else {
                        throw EngineError.protocolMismatch(app: appProtocolVersion, engine: h.protocolVersion)
                    }
                    helloInfo = h
                    return h
                case .error(let e):
                    if e.code == "protocol-mismatch" {
                        throw EngineError.protocolMismatch(app: appProtocolVersion, engine: nil)
                    }
                    throw EngineError.engine(code: e.code, message: e.message)
                default:
                    continue
                }
            }
        } catch let e as EngineError {
            if case .protocolMismatch = e { await stop() }
            throw e
        }
        throw EngineError.engine(code: "no-hello", message: "the engine ended the request without a hello")
    }

    public func scan(modules: [String]) throws -> EngineCall {
        try requireHello()
        return try open(.scan(modules: modules))
    }

    public func plan(session: String, items: [String], confirmed: [String: Bool] = [:],
                     removal: Removal = .trash) throws -> EngineCall {
        try requireHello()
        return try open(.plan(session: session, items: items, confirmed: confirmed, removal: removal))
    }

    public func execute(plan: String, dryRun: Bool, removal: Removal = .trash,
                        confirmedPermanent: Int? = nil) throws -> EngineCall {
        try requireHello()
        return try open(.execute(plan: plan, dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent))
    }

    public func plan(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
                     quitOwners: [String]) throws -> EngineCall {
        try requireHello()
        return try open(.withOwners(.plan(session: session, items: items, confirmed: confirmed, removal: removal),
                                    quitOwners: quitOwners))
    }

    public func execute(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                        quitOwners: [String]) throws -> EngineCall {
        try requireHello()
        return try open(.withOwners(.execute(plan: plan, dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent),
                                    quitOwners: quitOwners))
    }

    public func ignore(_ op: IgnoreOp, module: String, path: String? = nil) throws -> EngineCall {
        try requireHello()
        return try open(.ignore(op: op, module: module, path: path))
    }

    public func roots(_ op: RootsOp, module: String, path: String? = nil) throws -> EngineCall {
        try requireHello()
        return try open(.roots(op: op, module: module, path: path))
    }

    public func status() throws -> EngineCall {
        try requireHello()
        return try open(.status)
    }

    public func reopenOwed() async throws -> [String] {
        try requireHello()
        for try await ev in try open(.reopenOwed).events {
            if case .reopened(let e) = ev { return e.names }
            try Self.refusal(ev)
        }
        throw Self.noAnswer
    }

    // MARK: Newer data

    public func dataState() async throws -> DataState {
        try requireHello()
        for try await ev in try open(.dataState).events {
            if case .dataState(let s) = ev { return s }
            try Self.refusal(ev)
        }
        throw Self.noAnswer
    }

    public func dataIndex(_ index: String) async throws -> [DataIndexEntry] {
        try requireHello()
        for try await ev in try open(.dataIndex(index: index)).events {
            if case .dataIndex(let e) = ev { return e.newer }
            try Self.refusal(ev)
        }
        throw Self.noAnswer
    }

    public func dataInstall(kind: String, file: String) async throws {
        try requireHello()
        for try await ev in try open(.dataInstall(kind: kind, file: file)).events {
            if case .dataInstall = ev { return }
            try Self.refusal(ev)
        }
        throw Self.noAnswer
    }

    public func dataClear() async throws {
        try requireHello()
        for try await ev in try open(.dataClear).events {
            if case .dataClear = ev { return }
            try Self.refusal(ev)
        }
        throw Self.noAnswer
    }

    private static let noAnswer = EngineError.engine(code: "no-answer", message: "The engine gave no answer.")

    private static func refusal(_ event: EngineEvent) throws {
        if case .error(let e) = event { throw EngineError.engine(code: e.code, message: e.message) }
    }

    public func memory() throws -> EngineCall {
        try requireHello()
        return try open(.memory)
    }

    public func quit(snapshot: String, row: String, force: Bool) throws -> EngineCall {
        try requireHello()
        return try open(.quit(snapshot: snapshot, row: row, force: force))
    }

    public func free() throws -> EngineCall {
        try requireHello()
        return try open(.free)
    }

    public func startup() throws -> EngineCall {
        try requireHello()
        return try open(.startup)
    }

    public func startupChange(snapshot: String, row: String, action: StartupAction, dryRun: Bool) throws -> EngineCall {
        try requireHello()
        return try open(.startupChange(snapshot: snapshot, row: row, action: action, dryRun: dryRun))
    }

    /// Asks the engine to cancel a running scan or run. The target's own
    /// stream ends with its normal terminal event.
    public func cancel(_ requestID: String) throws {
        try requireHello()
        counter += 1
        try write(try EngineRequest.cancel(target: requestID).encoded(id: "c\(counter)"))
    }

    // MARK: The Overview

    /// The Overview requests go out only when the engine's hello listed the
    /// `overview` capability. Without it nothing is written.
    private func requireOverview() throws {
        try requireHello()
        guard helloInfo?.capabilities.contains(overviewCapability) == true else {
            throw EngineError.engine(code: "unsupported", message: "This engine does not offer the Overview.")
        }
    }

    public func scanOverview(skip: [String] = []) async throws -> EngineCall {
        try requireOverview()
        return try open(.overviewScan(skip: skip))
    }

    /// The Overview scan of some steps again. `only` and `base` are sent only when both are given, and then without
    /// `skip`; the engine must list `overview-only`. With either one empty this is the full scan.
    public func scanOverview(skip: [String] = [], only: [String], base: String) async throws -> EngineCall {
        guard !only.isEmpty, !base.isEmpty else { return try await scanOverview(skip: skip) }
        try requireOverview()
        guard helloInfo?.capabilities.contains(overviewOnlyCapability) == true else {
            throw EngineError.engine(code: "unsupported", message: "This engine does not offer the scan of a part again.")
        }
        return try open(.overviewScanPart(only: only, base: base))
    }

    /// Skips one step of the running Overview that `requestID` names.
    public func cancel(_ requestID: String, step: String) async throws {
        try requireOverview()
        counter += 1
        try write(try EngineRequest.cancelStep(target: requestID, step: step).encoded(id: "c\(counter)"))
    }

    public func planOverview(session: String, items: [String], confirmed: [String: Bool] = [:],
                             startup: OverviewStartupRequest? = nil, quitOwners: [String] = []) async throws -> EngineCall {
        try requireOverview()
        return try open(.withOwners(.overviewPlan(session: session, items: items, confirmed: confirmed, startup: startup),
                                    quitOwners: quitOwners))
    }

    public func executeOverview(plan: String, dryRun: Bool, startupCount: Int? = nil, quitOwners: [String] = []) async throws -> EngineCall {
        try requireOverview()
        return try open(.withOwners(.overviewExecute(plan: plan, dryRun: dryRun, startupCount: startupCount), quitOwners: quitOwners))
    }

    // MARK: Quit to uninstall and permissions

    /// These go out only when the engine's hello listed the capability.
    private func require(_ capability: String) throws {
        try requireHello()
        guard helloInfo?.capabilities.contains(capability) == true else {
            throw EngineError.engine(code: "unsupported", message: "This engine does not offer this.")
        }
    }

    public func planApps(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
                         quitApps: [String], settingsApps: [String]) async throws -> EngineCall {
        try require(quitToUninstallCapability)
        return try open(.planApps(session: session, items: items, confirmed: confirmed, removal: removal,
                                  quitApps: quitApps, settingsApps: settingsApps))
    }

    public func executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                            quitApps: [String], settingsApps: [String]) async throws -> EngineCall {
        try require(quitToUninstallCapability)
        return try open(.executeApps(plan: plan, dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent,
                                     quitApps: quitApps, settingsApps: settingsApps))
    }

    public func planApps(session: String, items: [String], confirmed: [String: Bool], removal: Removal,
                         quitApps: [String], settingsApps: [String], quitOwners: [String]) async throws -> EngineCall {
        try require(quitToUninstallCapability)
        return try open(.withOwners(.planApps(session: session, items: items, confirmed: confirmed, removal: removal,
                                              quitApps: quitApps, settingsApps: settingsApps), quitOwners: quitOwners))
    }

    public func executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?,
                            quitApps: [String], settingsApps: [String], quitOwners: [String]) async throws -> EngineCall {
        try require(quitToUninstallCapability)
        return try open(.withOwners(.executeApps(plan: plan, dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent,
                                                 quitApps: quitApps, settingsApps: settingsApps), quitOwners: quitOwners))
    }

    public func quitDecision(plan: String, appKey: String, pending: Int, decision: QuitAnswer) async throws -> EngineCall {
        try require(quitToUninstallCapability)
        return try open(.quitDecision(plan: plan, appKey: appKey, pending: pending, decision: decision))
    }

    public func permissions() async throws -> EngineCall {
        try require(permissionsCapability)
        return try open(.permissions)
    }

    public func permissionsReset(snapshot: String, app: String, services: [String], dryRun: Bool) async throws -> EngineCall {
        try require(permissionsCapability)
        return try open(.permissionsReset(snapshot: snapshot, app: app, services: services, dryRun: dryRun))
    }

    // MARK: Files

    /// The Files requests go out only when the engine's hello listed the module.
    private func requireFiles() throws {
        try requireHello()
        guard helloInfo?.modules?.contains(where: { $0.id == filesModuleID }) == true else {
            throw EngineError.engine(code: "unsupported", message: "This engine does not offer Large Files.")
        }
    }

    public func scanFiles(folder: String?, minSize: Int64, recentDays: Int, duplicates: Bool, sizes: Bool) async throws -> EngineCall {
        try requireFiles()
        return try open(.scanFiles(folder: folder, minSize: minSize, recentDays: recentDays, duplicates: duplicates, sizes: sizes))
    }

    public func planFiles(session: String, items: [String], confirmed: [String: Bool],
                          confirmedCount: Int?) async throws -> EngineCall {
        try requireFiles()
        return try open(.planFiles(session: session, items: items, confirmed: confirmed, confirmedCount: confirmedCount))
    }

    /// Similar photos go out only to an engine that lists the capability: another one would ignore `images`.
    public func scanImages(folder: String?, minSize: Int64, recentDays: Int) async throws -> EngineCall {
        try requireFiles()
        try require(similarPhotosCapability)
        return try open(.scanImages(folder: folder, minSize: minSize, recentDays: recentDays))
    }

    public func planSimilar(session: String, groups: [SimilarGroup], confirmed: [String: Bool],
                            confirmedCount: Int?) async throws -> EngineCall {
        try requireFiles()
        try require(similarPhotosCapability)
        let ids = groups.reduce(0) { $0 + $1.keep.count + $1.remove.count }
        guard !groups.isEmpty, groups.count <= SimilarGroup.maxGroups, ids <= SimilarGroup.maxIDs,
              !groups.contains(where: { $0.keep.isEmpty || $0.remove.isEmpty }) else {
            throw EngineError.engine(code: "bad-request", message: "These pictures cannot be planned in one go.")
        }
        return try open(.planSimilar(session: session, groups: groups, confirmed: confirmed, confirmedCount: confirmedCount))
    }

    // MARK: The root helper

    /// Tells the engine whether the helper is ready. The engine answers with the same state.
    public func helperState(ready: Bool, questions: Bool = false, build: String) throws -> EngineCall {
        try requireHello()
        return try open(.helperState(ready: ready, build: build, questions: questions))
    }

    /// Puts an item the helper moved back. Only an engine that lists `root-helper` takes it.
    public func rootRestore(record: String, dryRun: Bool) throws -> EngineCall {
        try requireHello()
        guard helloInfo?.capabilities.contains(RootRelay.capability) == true else {
            throw EngineError.engine(code: "unsupported", message: "This engine does not offer this.")
        }
        return try open(.rootRestore(record: record, dryRun: dryRun))
    }

    /// Resets the background items list through the helper. Only an engine that lists `startup-root` takes it.
    public func startupReset(dryRun: Bool) throws -> EngineCall {
        try requireHello()
        guard helloInfo?.capabilities.contains(StartupText.rootCapability) == true else {
            throw EngineError.engine(code: "unsupported", message: "This engine does not offer this.")
        }
        return try open(.startupReset(dryRun: dryRun))
    }

    /// The menu bar panel's figures. Only an engine that lists `vitals` takes it.
    public func vitals(trash: Bool) async throws -> EngineCall {
        try require(vitalsCapability)
        return try open(.vitals(trash: trash))
    }

    // MARK: Protection

    public func agentsScan(projects: [String]) async throws -> EngineCall {
        try require(agentsCapability)
        // An older engine is never asked for a line it does not know.
        let access = helloInfo?.capabilities.contains(agentsAccessCapability) == true
        return try open(.agentsScan(projects: projects, access: access))
    }

    public func agentsIgnore(_ action: AgentsIgnoreAction, entry: AgentsKeepEntry?) async throws -> EngineCall {
        try require(agentsCapability)
        return try open(.agentsIgnore(action: action, entry: entry))
    }

    public func agentsPlan(path: String, sha256: String) async throws -> EngineCall {
        try require(agentsCapability)
        return try open(.agentsPlan(path: path, sha256: sha256))
    }

    public func agentsExecute(plan: String, dryRun: Bool) async throws -> EngineCall {
        try require(agentsCapability)
        return try open(.agentsExecute(plan: plan, dryRun: dryRun))
    }

    public func agentsText(path: String, sha256: String) async throws -> EngineCall {
        try require(agentsCapability)
        return try open(.agentsText(path: path, sha256: sha256))
    }

    public func wifiList() async throws -> EngineCall {
        try require(wifiNetworksCapability)
        return try open(.wifiList)
    }

    public func wifiForget(ids: [String]) async throws -> EngineCall {
        try require(wifiNetworksCapability)
        return try open(.wifiForget(ids: ids))
    }

    public func extensionsList() async throws -> EngineCall {
        try require(extensionsCapability)
        return try open(.extensionsList)
    }

    public func extensionSet(item: String, on: Bool) async throws -> EngineCall {
        try require(extensionsCapability)
        return try open(.extensionSet(item: item, on: on))
    }

    public func updatesCheck() async throws -> EngineCall {
        try require(updatesCheckCapability)
        return try open(.updatesCheck)
    }

    public func selfCheck() async throws -> EngineCall {
        try require(selfUpdateCapability)
        return try open(.selfCheck)
    }

    public func selfFetch(newVersion: String) async throws -> EngineCall {
        try require(selfUpdateCapability)
        return try open(.selfFetch(newVersion: newVersion))
    }

    public func updateInstall(id: String, newVersion: String, onlyClosed: Bool) async throws -> EngineCall {
        try require(updateInstallCapability)
        return try open(.updateInstall(id: id, newVersion: newVersion, onlyClosed: onlyClosed))
    }

    public func maintenanceState() async throws -> EngineCall {
        try require(maintenanceCapability)
        return try open(.maintenanceState)
    }

    public func maintenanceRun(task: MaintenanceTask) async throws -> EngineCall {
        try require(maintenanceCapability)
        return try open(.maintenanceRun(task: task))
    }

    public func snapshotsDelete(ids: [String]) async throws -> EngineCall {
        try require(maintenanceCapability)
        return try open(.snapshotsDelete(ids: ids))
    }

    /// The Protection requests go out only when the engine's hello listed `protect`.
    public func protectScan() async throws -> EngineCall {
        try require(protectCapability)
        return try open(.protectScan)
    }

    public func protectPlan(scan: String, picks: [String], keeps: [String], deletePermanently: Bool) async throws -> EngineCall {
        try require(protectCapability)
        return try open(.protectPlan(scan: scan, picks: picks, keeps: keeps, deletePermanently: deletePermanently))
    }

    public func protectExecute(plan: String, dryRun: Bool, confirmedCount: Int?) async throws -> EngineCall {
        try require(protectCapability)
        return try open(.protectExecute(plan: plan, dryRun: dryRun, confirmedCount: confirmedCount))
    }

    /// The helper's requests go out only when the hello listed `protect-root` as well.
    public func protectRootPlan(picks: [String]) async throws -> EngineCall {
        try require(protectCapability)
        try require(protectRootCapability)
        return try open(.protectRootPlan(picks: picks))
    }

    public func protectCheck(path: String) async throws -> EngineCall {
        try require(protectCapability)
        try require(protectCheckCapability)
        return try open(.protectCheck(path: path))
    }

    public func protectFile(path: String) async throws -> EngineCall {
        try require(protectCapability)
        try require(protectFileCapability)
        return try open(.protectFile(path: path))
    }

    public func protectRootPlan(finding: String) async throws -> EngineCall {
        try require(protectCapability)
        try require(protectRootCapability)
        try require(protectRootFileCapability)
        return try open(.protectRootPlanFinding(finding: finding))
    }

    public func protectQuarantine(root: Bool) async throws -> EngineCall {
        try require(protectCapability)
        if root { try require(protectRootCapability) }
        return try open(.protectQuarantine(root: root))
    }

    public func protectRestore(record: String, dryRun: Bool, root: Bool) async throws -> EngineCall {
        try require(protectCapability)
        if root { try require(protectRootCapability) }
        return try open(.protectRestore(record: record, dryRun: dryRun, root: root))
    }

    public func protectRootExecute(plan: String, dryRun: Bool) async throws -> EngineCall {
        try require(protectCapability)
        try require(protectRootCapability)
        return try open(.protectRootExecute(plan: plan, dryRun: dryRun))
    }

    public func protectKeepList() async throws -> EngineCall {
        try require(protectCapability)
        return try open(.protectIgnoreList)
    }

    public func protectKeepRemove(_ entry: ProtectKeepEntry) async throws -> EngineCall {
        try require(protectCapability)
        return try open(.protectIgnoreRemove(entry: entry))
    }

    // MARK: Network

    /// The Network requests go out only when the engine's hello listed `network`. Both read only.
    public func netSnapshot(names: Bool) async throws -> EngineCall {
        try require(networkCapability)
        return try open(.netSnapshot) { try Self.netSnapshotLine(id: $0, names: names) }
    }

    /// The net_snapshot request line. `names` is sent only when true; without it the engine reads no names.
    static func netSnapshotLine(id: String, names: Bool) throws -> Data {
        guard names else { return try EngineRequest.netSnapshot.encoded(id: id) }
        var o = try JSONSerialization.jsonObject(with: EngineRequest.netSnapshot.encoded(id: id)) as? [String: Any] ?? [:]
        o["names"] = true
        return try JSONSerialization.data(withJSONObject: o, options: [.sortedKeys, .withoutEscapingSlashes])
    }

    public func netMap() async throws -> EngineCall {
        try require(networkCapability)
        return try open(.netMap)
    }

    // MARK: Network history

    /// The history requests go out only when the engine's hello listed `network-history`. Each waits for its answer.
    public func netLive(after: Int) async throws -> NetLiveEvent {
        try require(networkHistoryCapability)
        return try await NetHistoryReply.live(of: open(.netLive(after: after)))
    }

    public func netHistory(app: String, before: String, limit: Int) async throws -> NetHistoryEvent {
        try require(networkHistoryCapability)
        return try await NetHistoryReply.history(of: open(.netHistory(app: app, before: before, limit: limit)))
    }

    public func netHistoryClear() async throws -> NetLiveEvent {
        try require(networkHistoryCapability)
        return try await NetHistoryReply.live(of: open(.netHistoryClear))
    }

    public func netHistoryRecord(_ on: Bool) async throws -> NetLiveEvent {
        try require(networkHistoryCapability)
        return try await NetHistoryReply.live(of: open(.netHistoryRecord(on: on)))
    }

    // MARK: Agent log

    /// The agent log requests go out only when the engine's hello listed `agentlog`.
    public func agentlogState() async throws -> AgentLogState {
        try require(agentLogCapability)
        return try await AgentLogReply.state(of: open(.agentlogState))
    }

    public func agentlogSet(on: Bool, keep: AgentLogKeep) async throws -> AgentLogState {
        try require(agentLogCapability)
        return try await AgentLogReply.state(of: open(.agentlogSet(on: on, keep: keep)))
    }

    public func agentlogClear() async throws -> AgentLogState {
        try require(agentLogCapability)
        return try await AgentLogReply.state(of: open(.agentlogClear))
    }

    public func agentlogList(_ filter: AgentLogFilter, limit: Int, page: String) async throws -> AgentLogList {
        try require(agentLogCapability)
        return try await AgentLogReply.list(of: open(.agentlogList(filter: filter, limit: limit, page: page)))
    }

    public func agentlogEntries(session: String, action: String, agent: String, limit: Int,
                                page: String) async throws -> AgentLogEntries {
        try require(agentLogCapability)
        return try await AgentLogReply.entries(of: open(.agentlogEntries(session: session, action: action,
                                                                         agent: agent, limit: limit, page: page)))
    }

    public func agentlogSessions(_ filter: AgentLogFilter) async throws -> AgentLogSessions {
        try require(agentLogCapability)
        return try await AgentLogReply.sessions(of: open(.agentlogSessions(filter: filter)))
    }

    public func agentlogActivity() async throws -> AgentLogActivity {
        try require(agentLogCapability)
        return try await AgentLogReply.activity(of: open(.agentlogActivity))
    }

    public func agentlogExport(_ filter: AgentLogFilter, format: String, path: String) async throws -> AgentLogExported {
        try require(agentLogCapability)
        return try await AgentLogReply.exported(of: open(.agentlogExport(filter: filter, format: format, path: path)))
    }

    /// The one call that stays open. The caller cancels it by its id.
    public func agentlogWatch() async throws -> EngineCall {
        try require(agentLogCapability)
        return try open(.agentlogWatch)
    }

    public func agentlogRuns(_ filter: AgentLogFilter, limit: Int, page: String) async throws -> AgentLogSessions {
        try await agentlog(.agentlogRuns(filter: filter, limit: limit, page: page), AgentLogReply.sessions(of:))
    }

    public func agentlogSession(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogSessionInfo {
        try await agentlog(.agentlogSession(agent: agent, session: session, span: span), AgentLogReply.session(of:))
    }

    public func agentlogLanes(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogLanes {
        try await agentlog(.agentlogLanes(agent: agent, session: session, span: span), AgentLogReply.lanes(of:))
    }

    public func agentlogSteps(agent: String, session: String, query: AgentLogStepQuery) async throws -> AgentLogSteps {
        try await agentlog(.agentlogSteps(agent: agent, session: session, query: query), AgentLogReply.steps(of:))
    }

    public func agentlogFiles(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogFiles {
        try await agentlog(.agentlogFiles(agent: agent, session: session, span: span), AgentLogReply.files(of:))
    }

    public func agentlogContext(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogContext {
        try await agentlog(.agentlogContext(agent: agent, session: session, span: span), AgentLogReply.context(of:))
    }

    public func agentlogControl(_ action: AgentControlAction, agent: String,
                                session: String) async throws -> AgentLogControlResult {
        try await agentlog(.agentlogControl(action, agent: agent, session: session), AgentLogReply.control(of:))
    }

    public func agentlogHeld() async throws -> AgentLogHeld {
        try await agentlog(.agentlogHeld, AgentLogReply.held(of:))
    }

    public func agentWatchLooking(_ looking: Bool) async throws {
        _ = try await agentlog(.agentWatchLooking(looking), AgentLogReply.looking(of:))
    }

    public func agentlogCuts() async throws -> AgentLogCuts {
        try await agentlog(.agentlogCuts, AgentLogReply.cuts(of:))
    }

    public func agentlogHoldList(agent: String, session: String) async throws -> AgentLogHoldList {
        try await agentlog(.agentlogHoldList(agent: agent, session: session), AgentLogReply.holdList(of:))
    }

    public func agentlogHold(plan: String, ids: [String], apply: Bool) async throws -> AgentLogHoldResult {
        try await agentlog(.agentlogHold(plan: plan, ids: ids, apply: apply), AgentLogReply.hold(of:))
    }

    public func agentlogPrograms(agent: String, session: String, span: AgentLogSpan?) async throws -> AgentLogPrograms {
        try await agentlog(.agentlogPrograms(agent: agent, session: session, span: span), AgentLogReply.programs(of:))
    }

    public func agentlogStep(agent: String, session: String, id: String) async throws -> AgentLogStepDetail {
        try await agentlog(.agentlogStep(agent: agent, session: session, id: id), AgentLogReply.step(of:))
    }

    /// A read of the pages: when the page is left, the engine is told to stop working on it.
    private func agentlog<T: Sendable>(_ request: EngineRequest,
                                       _ read: @Sendable (EngineCall) async throws -> T) async throws -> T {
        try require(agentLogCapability)
        try Task.checkCancellation()
        let call = try open(request)
        return try await withTaskCancellationHandler {
            try await read(call)
        } onCancel: {
            Task { try? await self.cancel(call.id) }
        }
    }

    // MARK: Firewall

    /// The firewall requests go out only when the engine's hello listed `firewall`. Each waits for its one answer.
    public func firewallState() async throws -> FwState {
        try require(firewallCapability)
        return try await FirewallReply.state(of: open(.fwList))
    }

    public func firewallAdd(_ rule: FwNewRule) async throws -> FwState {
        try require(firewallCapability)
        return try await FirewallReply.state(of: open(.fwChange(change: "add", rule: rule, ruleID: nil)))
    }

    public func firewallRemove(id: String) async throws -> FwState {
        try require(firewallCapability)
        return try await FirewallReply.state(of: open(.fwChange(change: "remove", rule: nil, ruleID: id)))
    }

    public func firewallEnable(_ on: Bool) async throws -> FwState {
        try require(firewallCapability)
        return try await FirewallReply.state(of: open(.fwEnable(on: on)))
    }

    public func firewallList(_ list: String, on: Bool) async throws -> FwState {
        try require(firewallCapability)
        return try await FirewallReply.state(of: open(.fwLists(list: list, on: on)))
    }

    /// The list requests go out only when the engine's hello listed `firewall-lists`.
    public func firewallListImport(path: String, name: String, action: String) async throws -> FwState {
        try require(firewallListsCapability)
        return try await FirewallReply.state(of: open(.fwListImport(path: path, name: name, action: action)))
    }

    public func firewallListRemove(id: String) async throws -> FwState {
        try require(firewallListsCapability)
        return try await FirewallReply.state(of: open(.fwListRemove(id: id)))
    }

    public func firewallListExport(id: String, path: String) async throws -> FwExported {
        try require(firewallListsCapability)
        return try await FirewallReply.exported(of: open(.fwListExport(id: id, path: path)))
    }

    public func firewallListSearch(id: String, query: String, offset: Int = 0) async throws -> FwListFound {
        try require(firewallListsCapability)
        return try await FirewallReply.found(of: open(.fwListSearch(id: id, query: query, offset: offset)))
    }

    public func firewallCategory(_ category: String, on: Bool) async throws -> FwState {
        try require(firewallListsCapability)
        return try await FirewallReply.state(of: open(.fwCategory(category: category, on: on)))
    }

    public func firewallLog(filter: String, before: String, limit: Int) async throws -> FwLogPage {
        try require(firewallListsCapability)
        return try await FirewallReply.log(of: open(.fwLog(filter: filter, before: before, limit: limit)))
    }

    public func firewallStrict(_ on: Bool) async throws -> FwState {
        try require(firewallCapability)
        return try await FirewallReply.state(of: open(.fwStrict(on: on)))
    }

    public func firewallAsks() async throws -> FwAsksEvent {
        try require(firewallCapability)
        return try await FirewallReply.asks(of: open(.fwAsks))
    }

    public func firewallAnswer(question: UInt64, allow: Bool) async throws {
        try require(firewallCapability)
        try await FirewallReply.answered(of: open(.fwAnswer(question: question, allow: allow)))
    }

    /// The place requests go out only when the engine's hello listed `geo-places`.
    public func firewallRuleSet(id: String, on: Bool) async throws -> FwState {
        try require(geoPlacesCapability)
        return try await FirewallReply.state(of: open(.fwRuleSet(id: id, on: on)))
    }

    public func geoSearch(query: String, limit: Int) async throws -> GeoPlacesPage {
        try require(geoPlacesCapability)
        return try await FirewallReply.places(of: open(.geoSearch(query: query, limit: limit)))
    }

    public func netShapes(codes: [String]) async throws -> NetShapesPage {
        try require(geoPlacesCapability)
        return try await FirewallReply.shapes(of: open(.netShapes(codes: codes)))
    }

    /// Writes one request that has no answer of its own: an event or a reply for a call
    /// the engine opened. The engine answers only when it refuses it, and that answer is logged.
    public func sendRoot(_ request: EngineRequest) throws {
        try requireHello()
        switch request {
        case .rootEvent, .rootReply: break
        default: throw EngineError.engine(code: "unsupported", message: "Only a helper event or reply is sent this way.")
        }
        counter += 1
        try write(try request.encoded(id: "r\(counter)"))
    }

    /// Closes stdin so the engine finishes its work and exits, and waits for
    /// it. After the grace period the engine is terminated, and a little later
    /// killed, unless it is in the middle of changing the Mac.
    public func stop() async {
        guard process != nil, exited == nil else { return }
        stopRequested = true
        closeStdin()
        if killer == nil {
            let grace = self.grace
            killer = Task { [weak self] in
                try? await Task.sleep(for: grace)
                if Task.isCancelled { return }
                await self?.terminateNow()
                // Looks again until the process has ended: a change can finish and the engine still hang.
                repeat {
                    try? await Task.sleep(for: Self.killAfter)
                    if Task.isCancelled { return }
                } while await self?.killNow() == false
            }
        }
        await withCheckedContinuation { (c: CheckedContinuation<Void, Never>) in
            if exited != nil { c.resume() } else { exitWaiters.append(c) }
        }
    }

    /// Makes the client ready for a new process after the engine ended: the
    /// next `hello()` starts it and says hello again. An engine that is still
    /// running is stopped first. Nothing of the old process is reused.
    public func restart() async {
        if process != nil, exited == nil { await stop() }
        killer?.cancel()
        process = nil; stdin = nil; monitor = nil; killer = nil
        streams = [:]
        changing = []
        watches = []
        leftToFinish = false
        helloInfo = nil; helloPending = false
        stopRequested = false
        exited = nil
        exitWaiters = []
        // The counter is not reset: a late forget(id) or cancel(oldRunID) of the old
        // process must never reach a new request that has the same id.
        exitBox.renew(); logBox.renew(); rootCallBox.renew()
    }

    // MARK: Start and exit

    /// Starts the engine process. hello() does this by itself.
    public func start() throws {
        guard process == nil else { throw EngineError.alreadyStarted }
        // Writing to an engine that has gone must fail with an error, not a signal.
        signal(SIGPIPE, SIG_IGN)

        let p = Process()
        p.executableURL = executable
        p.arguments = ["serve"]
        p.environment = Self.minimalEnvironment()
        let inPipe = Pipe(), outPipe = Pipe(), errPipe = Pipe()
        p.standardInput = inPipe
        p.standardOutput = outPipe
        p.standardError = errPipe
        let (endStream, endCont) = AsyncStream.makeStream(of: EngineExit.self, bufferingPolicy: .bufferingNewest(1))
        let outHandle = outPipe.fileHandleForReading
        let errHandle = errPipe.fileHandleForReading
        let limit = lineLimit
        let out = Self.lines(of: outHandle, limit: limit)
        let err = Self.lines(of: errHandle, limit: limit)
        let handles = [outHandle, errHandle]
        let ends = [out.end, err.end]
        p.terminationHandler = { proc in
            endCont.yield(EngineExit(status: proc.terminationStatus,
                                     bySignal: proc.terminationReason == .uncaughtSignal))
            endCont.finish()
            // A child of the engine can keep a pipe open for as long as it lives.
            Task {
                try? await Task.sleep(for: Self.pipeGrace)
                for h in handles { h.readabilityHandler = nil }
                for end in ends { end.finish() }
            }
        }
        do { try p.run() } catch {
            throw EngineError.launchFailed("\(executable.path): \(error.localizedDescription)")
        }
        process = p
        stdin = inPipe.fileHandleForWriting

        let errTask = Task { [weak self] in
            for await piece in err.stream {
                switch piece {
                case .line(let line): await self?.appendLog(line)
                case .dropped(let size, _): await self?.appendLog("stderr line of \(size) bytes dropped: over the line limit")
                }
            }
        }
        monitor = Task { [weak self] in
            for await piece in out.stream {
                switch piece {
                case .line(let line): await self?.receive(line)
                case .dropped(let size, let head): await self?.dropped(size: size, head: head)
                }
            }
            await errTask.value
            var end: EngineExit?
            for await e in endStream { end = e; break }
            await self?.engineEnded(end ?? EngineExit(status: -1))
        }
    }

    /// Splits what a pipe delivers into lines as soon as they are complete.
    private static func lines(of handle: FileHandle, limit: Int)
        -> (stream: AsyncStream<LinePiece>, end: AsyncStream<LinePiece>.Continuation) {
        let (stream, cont) = AsyncStream.makeStream(of: LinePiece.self, bufferingPolicy: .unbounded)
        let splitter = LineSplitter(limit: limit)
        handle.readabilityHandler = { fh in
            let data = fh.availableData
            if data.isEmpty {
                fh.readabilityHandler = nil
                if let rest = splitter.finish() { cont.yield(rest) }
                cont.finish()
                return
            }
            for piece in splitter.feed(data) { cont.yield(piece) }
        }
        return (stream, cont)
    }

    private func engineEnded(_ end: EngineExit) {
        guard exited == nil else { return }
        var e = end
        e.requested = stopRequested
        exited = e
        killer?.cancel()
        closeStdin()
        let open = streams
        streams = [:]
        for (_, c) in open { c.finish(throwing: EngineError.engineExited(e)) }
        exitContinuation.yield(e)
        exitContinuation.finish()
        logContinuation.finish()
        let waiters = exitWaiters
        exitWaiters = []
        for w in waiters { w.resume() }
    }

    private func terminateNow() {
        if exited == nil, let p = process, p.isRunning { p.terminate() }
    }

    /// Only the process this client started, and not while it may be halfway through a removal.
    /// False while a change is open and it has to be asked again.
    private func killNow() -> Bool {
        guard exited == nil, let p = process, p.isRunning else { return true }
        guard changing.isEmpty else {
            if !leftToFinish { appendLog("the engine is still changing the Mac: it is left to finish") }
            leftToFinish = true
            return false
        }
        kill(p.processIdentifier, SIGKILL)
        return true
    }

    private func closeStdin() {
        if let h = stdin { try? h.close(); stdin = nil }
    }

    // MARK: Requests and events

    private func requireHello() throws {
        if let e = exited { throw EngineError.engineExited(e) }
        guard helloInfo != nil else { throw EngineError.helloRequired }
    }

    private func open(_ req: EngineRequest) throws -> EngineCall {
        try open(req) { try req.encoded(id: $0) }
    }

    /// Opens a request whose line `line` writes for the id it is given.
    private func open(_ req: EngineRequest, line: (String) throws -> Data) throws -> EngineCall {
        if let e = exited { throw EngineError.engineExited(e) }
        guard process != nil else { throw EngineError.notStarted }
        counter += 1
        let id = "\(counter)"
        let (stream, cont) = AsyncThrowingStream<EngineEvent, Error>.makeStream()
        streams[id] = cont
        if req == .agentlogWatch { watches.insert(id) }
        cont.onTermination = { [weak self] _ in
            Task { await self?.forget(id) }
        }
        do {
            try write(try line(id))
        } catch {
            streams[id] = nil
            cont.finish()
            throw error
        }
        if req.changesTheMac { changing.insert(id) }
        return EngineCall(id: id, events: stream)
    }

    private func forget(_ id: String) { streams[id] = nil; watches.remove(id) }

    private func write(_ line: Data) throws {
        guard let h = stdin else {
            if let e = exited { throw EngineError.engineExited(e) }
            throw EngineError.writeFailed("stdin is closed")
        }
        do { try h.write(contentsOf: line + Data([0x0A])) } catch {
            throw EngineError.writeFailed(error.localizedDescription)
        }
    }

    private func receive(_ line: String) {
        guard let data = line.data(using: .utf8), !data.isEmpty else { return }
        if let call = RootCall(line: data) {
            rootCallBox.continuation.yield(call)
            return
        }
        let event: EngineEvent
        do { event = try EngineEvent.decode(line: data) } catch {
            struct Env: Decodable { var request_id: String? }
            let id = (try? JSONDecoder().decode(Env.self, from: data))?.request_id ?? ""
            appendLog("undecodable engine line: \(error.localizedDescription)")
            lostAnswer(id)
            if let c = streams.removeValue(forKey: id) {
                c.finish(throwing: EngineError.badEvent(error.localizedDescription))
            }
            return
        }
        let id = event.requestID
        // Also when nobody reads the answers any more.
        // A watch sends the same activity event as the request's answer: only an error ends it.
        let terminal = watches.contains(id) ? event.isError : event.isTerminal
        if terminal { changing.remove(id) }
        guard let c = streams[id] else {
            if case .error(let e) = event, id.isEmpty {
                // The engine could not tell which request it means, so any of
                // them may wait for an answer that will not come.
                appendLog("engine error without a request: \(e.code): \(e.message)")
                let open = streams
                streams = [:]
                if !open.isEmpty { appendLog("ending \(open.count) open request(s) after that error") }
                for (_, c) in open {
                    c.finish(throwing: EngineError.badEvent("engine error without a request: \(e.code): \(e.message)"))
                }
            } else if case .error(let e) = event {
                appendLog("engine error for unknown request \"\(id)\": \(e.code): \(e.message)")
            } else {
                appendLog("event for unknown request \"\(id)\" dropped")
            }
            return
        }
        c.yield(event)
        if terminal {
            streams[id] = nil
            c.finish()
        }
    }

    /// A line of a change was lost. It may have been the last one, so the change is not waited for without end:
    /// after the limit a quit no longer leaves the engine running for it.
    private func lostAnswer(_ id: String) {
        guard changing.contains(id) else { return }
        Task { [weak self] in
            try? await Task.sleep(for: Self.lostAnswerLimit)
            await self?.stopWaiting(for: id)
        }
    }

    private static let lostAnswerLimit: Duration = .seconds(300)

    private func stopWaiting(for id: String) { changing.remove(id) }

    /// An engine line over the limit was dropped. If its first bytes name a
    /// request in flight, that request ends with an error: its answer is lost.
    private func dropped(size: Int, head: String) {
        appendLog("engine line of \(size) bytes dropped: over the \(lineLimit) byte limit")
        guard let id = Self.requestID(inHead: head) else { return }
        lostAnswer(id)
        guard let c = streams.removeValue(forKey: id) else { return }
        c.finish(throwing: EngineError.badEvent("an engine line of \(size) bytes was over the limit"))
    }

    /// The request id from the start of a JSON line, if it is there.
    static func requestID(inHead head: String) -> String? {
        guard let r = head.range(of: #""request_id":""#) else { return nil }
        let rest = head[r.upperBound...]
        guard let end = rest.firstIndex(of: "\"") else { return nil }
        return String(rest[..<end])
    }

    private func appendLog(_ line: String) {
        ring.append(line)
        if ring.count > Self.logCapacity { ring.removeFirst(ring.count - Self.logCapacity) }
        logContinuation.yield(line)
    }
}


/// What the line splitter hands out.
enum LinePiece: Sendable, Equatable {
    case line(String)
    /// A line longer than the limit. Only its size and first bytes are kept.
    case dropped(size: Int, head: String)
}

/// Collects bytes and hands out complete lines. Used from one handler at a time.
/// A line longer than `limit` bytes is not kept: its size and first bytes are
/// reported and reading goes on after its newline.
final class LineSplitter: @unchecked Sendable {
    static let headBytes = 256

    private let lock = NSLock()
    private let limit: Int
    private var buffer: [UInt8] = []
    /// Where the next newline search starts; everything before it has none.
    private var searchFrom = 0
    /// True while the rest of an over-long line is being skipped.
    private var skipping = false
    private var skipped = 0
    private var skippedHead: [UInt8] = []
    private var skippedLast: UInt8?

    init(limit: Int) { self.limit = max(1, limit) }

    func feed(_ data: Data) -> [LinePiece] {
        lock.lock(); defer { lock.unlock() }
        var out: [LinePiece] = []
        var chunk = data[...]
        if skipping {
            let nl = chunk.firstIndex(of: 0x0A)
            let part = chunk[..<(nl ?? chunk.endIndex)]
            skippedHead.append(contentsOf: part.prefix(Self.headBytes - skippedHead.count))
            skipped += part.count
            if let last = part.last { skippedLast = last }
            guard let nl else { return out }
            out.append(takeSkipped())
            chunk = chunk[chunk.index(after: nl)...]
        }
        buffer.append(contentsOf: chunk)
        var start = 0
        while let nl = buffer[searchFrom...].firstIndex(of: 0x0A) {
            var end = nl
            if end > start, buffer[end - 1] == 0x0D { end -= 1 }
            if end - start > limit {
                let head = buffer[start..<min(end, start + Self.headBytes)]
                out.append(.dropped(size: end - start, head: String(decoding: head, as: UTF8.self)))
            } else {
                out.append(.line(String(decoding: buffer[start..<end], as: UTF8.self)))
            }
            start = nl + 1
            searchFrom = start
        }
        if buffer.count - start > limit + 1 {
            // No newline yet and already too long, even if a CR ends it:
            // keep only the head and skip to the next newline.
            skipping = true
            skipped = buffer.count - start
            skippedHead = Array(buffer[start..<min(buffer.count, start + Self.headBytes)])
            skippedLast = buffer.last
            buffer = []
            searchFrom = 0
        } else {
            // One copy of the unfinished rest per chunk, not per line.
            if start > 0 { buffer.removeFirst(start) }
            searchFrom = buffer.count
        }
        return out
    }

    /// The skipped line as one piece, without a trailing CR, so its size is
    /// the same however the bytes arrived. Leaves skip mode.
    private func takeSkipped() -> LinePiece {
        if skippedLast == 0x0D {
            skipped -= 1
            if skippedHead.count > skipped { skippedHead.removeLast() }
        }
        let piece = LinePiece.dropped(size: skipped, head: String(decoding: skippedHead, as: UTF8.self))
        skipping = false; skipped = 0; skippedHead = []; skippedLast = nil
        return piece
    }

    /// The unterminated last line, under the same rules as any other line.
    func finish() -> LinePiece? {
        lock.lock(); defer { lock.unlock() }
        defer { buffer = []; searchFrom = 0 }
        if skipping { return takeSkipped() }
        var end = buffer.count
        if end > 0, buffer[end - 1] == 0x0D { end -= 1 }
        if end == 0 { return nil }
        if end > limit {
            return .dropped(size: end, head: String(decoding: buffer[0..<min(end, Self.headBytes)], as: UTF8.self))
        }
        return .line(String(decoding: buffer[0..<end], as: UTF8.self))
    }
}


/// A stream that can be replaced: a restart gives a new one. Reading and
/// replacing it are guarded by a lock, so the client can hand it out without
/// waiting for the actor.
final class StreamBox<Element: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private let policy: AsyncStream<Element>.Continuation.BufferingPolicy
    private var _stream: AsyncStream<Element>
    private var _continuation: AsyncStream<Element>.Continuation

    init(policy: AsyncStream<Element>.Continuation.BufferingPolicy) {
        self.policy = policy
        (_stream, _continuation) = AsyncStream.makeStream(of: Element.self, bufferingPolicy: policy)
    }

    var stream: AsyncStream<Element> { lock.withLock { _stream } }
    var continuation: AsyncStream<Element>.Continuation { lock.withLock { _continuation } }

    func renew() {
        lock.withLock { (_stream, _continuation) = AsyncStream.makeStream(of: Element.self, bufferingPolicy: policy) }
    }
}


/// One call the engine asks the app to carry to the helper: a line of type `root_call`.
public struct RootCall: Sendable, Equatable {
    /// The window's request that caused the call.
    public let requestID: String
    /// The call's id, which the helper's `id` will be.
    public let call: String
    public let op: String
    /// The line as the engine sent it.
    public let line: Data

    /// Reads a line. Nil when it is not a `root_call` with a call id and an op.
    init?(line: Data) {
        // The cheap test first: most lines are not calls.
        guard line.range(of: Data(#""type":"root_call""#.utf8)) != nil,
              let o = try? JSONSerialization.jsonObject(with: line) as? [String: Any], o["type"] as? String == "root_call",
              let call = o["call"] as? String, !call.isEmpty, let op = o["op"] as? String, !op.isEmpty else { return nil }
        self.requestID = o["request_id"] as? String ?? ""
        self.call = call; self.op = op; self.line = line
    }

    public init(requestID: String, call: String, op: String, line: Data) {
        self.requestID = requestID; self.call = call; self.op = op; self.line = line
    }
}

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
                             startup: OverviewStartupRequest? = nil) async throws -> EngineCall {
        try requireOverview()
        return try open(.overviewPlan(session: session, items: items, confirmed: confirmed, startup: startup))
    }

    public func executeOverview(plan: String, dryRun: Bool, startupCount: Int? = nil) async throws -> EngineCall {
        try requireOverview()
        return try open(.overviewExecute(plan: plan, dryRun: dryRun, startupCount: startupCount))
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

    // MARK: The root helper

    /// Tells the engine whether the helper is ready. The engine answers with the same state.
    public func helperState(ready: Bool, build: String) throws -> EngineCall {
        try requireHello()
        return try open(.helperState(ready: ready, build: build))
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
    /// it. After the grace period the engine is terminated.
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
        p.terminationHandler = { proc in
            endCont.yield(EngineExit(status: proc.terminationStatus,
                                     bySignal: proc.terminationReason == .uncaughtSignal))
            endCont.finish()
        }
        do { try p.run() } catch {
            throw EngineError.launchFailed("\(executable.path): \(error.localizedDescription)")
        }
        process = p
        stdin = inPipe.fileHandleForWriting

        let outHandle = outPipe.fileHandleForReading
        let errHandle = errPipe.fileHandleForReading
        let limit = lineLimit
        let errTask = Task { [weak self] in
            for await piece in Self.lines(of: errHandle, limit: limit) {
                switch piece {
                case .line(let line): await self?.appendLog(line)
                case .dropped(let size, _): await self?.appendLog("stderr line of \(size) bytes dropped: over the line limit")
                }
            }
        }
        monitor = Task { [weak self] in
            for await piece in Self.lines(of: outHandle, limit: limit) {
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
    private static func lines(of handle: FileHandle, limit: Int) -> AsyncStream<LinePiece> {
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
        return stream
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
        return EngineCall(id: id, events: stream)
    }

    private func forget(_ id: String) { streams[id] = nil }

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
            if let c = streams.removeValue(forKey: id) {
                c.finish(throwing: EngineError.badEvent(error.localizedDescription))
            }
            return
        }
        let id = event.requestID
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
        if event.isTerminal {
            streams[id] = nil
            c.finish()
        }
    }

    /// An engine line over the limit was dropped. If its first bytes name a
    /// request in flight, that request ends with an error: its answer is lost.
    private func dropped(size: Int, head: String) {
        appendLog("engine line of \(size) bytes dropped: over the \(lineLimit) byte limit")
        guard let id = Self.requestID(inHead: head), let c = streams.removeValue(forKey: id) else { return }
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

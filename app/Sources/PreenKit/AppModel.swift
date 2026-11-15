import Foundation
import Observation

public enum FullDiskAccess: Equatable, Sendable { case granted, denied, unknown }

/// What quitting needs: nothing, or the person's word that a real run may be stopped.
public enum QuitDecision: Equatable, Sendable {
    case quitNow, askToStop
    /// A quit is already under way; a second one must not ask or reply again.
    case alreadyQuitting
}

/// The app's one model: the engine client, the modules and the sidebar choice.
@MainActor
@Observable
public final class AppModel {
    public enum State: Equatable, Sendable {
        case launching
        case ready
        case failed(message: String)
    }

    public private(set) var state: State = .launching
    public private(set) var engineVersion = ""
    public private(set) var modules: [ModuleModel] = []
    /// What the engine offers besides its modules, from its hello.
    public private(set) var capabilities: [String] = []
    /// The Memory screen's model; nil when the engine does not offer memory.
    public private(set) var memory: MemoryModel?
    /// The sidebar choice that stands for the Memory screen. It is no module
    /// of the engine, so it never clashes with one.
    public static let memoryID = "memory"
    /// The Startup screen's model; nil when the engine does not offer startup.
    public private(set) var startup: StartupModel?
    /// The sidebar choice that stands for the Startup screen.
    public static let startupID = "startup"
    public var selectedModuleID: String? {
        // A change of module puts the choice to delete permanently back to the Trash.
        didSet { if selectedModuleID != oldValue { for m in modules { m.resetRemoval() } } }
    }
    /// Unknown until the engine answers, and when it cannot.
    public private(set) var access: FullDiskAccess = .unknown
    public private(set) var accessLocations: [StatusLocation] = []
    /// The operations log the engine reported; nil from an older engine.
    public private(set) var logPath: String?
    /// True while a quit waits for a real run to finish its current item.
    public private(set) var quitting = false
    /// Set once a quit was accepted, so a second quit changes nothing.
    public private(set) var quitRequested = false
    @ObservationIgnored private var started = false

    /// The person chose to go on without Full Disk Access. Kept in memory only.
    public private(set) var continuedWithoutAccess = false

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let memoryTicker: any MemoryTicker
    /// The window's settings, handed to every module.
    public let preferences: Preferences
    @ObservationIgnored private var watcher: Task<Void, Never>?

    public init(client: any EngineService, now: @escaping @Sendable () -> Date = { Date() },
                memoryTicker: any MemoryTicker = SystemTicker(), preferences: Preferences = Preferences()) {
        self.client = client; self.now = now; self.memoryTicker = memoryTicker; self.preferences = preferences
    }

    public var selectedModule: ModuleModel? { modules.first { $0.id == selectedModuleID } }

    /// True when the sidebar shows the Memory entry: only when the engine says
    /// it offers memory.
    public var hasMemory: Bool { memory != nil }

    /// True when the sidebar shows the Startup entry: only when the engine
    /// says it offers startup.
    public var hasStartup: Bool { startup != nil }

    /// True while the Startup screen is the one chosen.
    public var startupSelected: Bool { selectedModuleID == Self.startupID && startup != nil }

    /// True while the Memory screen is the one chosen.
    public var memorySelected: Bool { selectedModuleID == Self.memoryID && memory != nil }

    /// The screen the access state calls for. The view only reads it.
    public var accessScreen: AccessScreen {
        // Never over a scan, a run, a question or a report: only when every module is at Start.
        if modules.contains(where: { $0.state != .start }) { return .none }
        return AccessGate.screen(access: access, locations: accessLocations, continued: continuedWithoutAccess)
    }

    /// True when any module is scanning, running or asking a question.
    public var anyBusy: Bool { modules.contains { $0.isBusy } }

    /// A real run (not a dry run) needs the person's word before the app quits.
    /// A dry run or a scan is stopped without asking.
    public var quitDecision: QuitDecision {
        if quitRequested { return .alreadyQuitting }
        let real = modules.contains { m in
            if case .running(_, _, _, let dry) = m.state { return !dry }
            return false
        }
        return real ? .askToStop : .quitNow
    }

    /// Records that a quit was accepted. Later quits then see `.alreadyQuitting`.
    public func beginQuit() { quitRequested = true }

    /// Closing the last window ends the app only when no real run is going;
    /// a run keeps the app open so the person can come back to it.
    public var closingLastWindowQuits: Bool {
        if quitRequested { return true }
        if case .askToStop = quitDecision { return false }
        return true
    }

    /// Asks every real run to stop after its current item, then waits until
    /// none is running any more (the engine answered or exited), at most `limit`.
    public func stopForQuit(limit: Duration = .seconds(120)) async {
        quitting = true
        for m in modules { await m.cancel() }
        let end = ContinuousClock.now + limit
        while modules.contains(where: { if case .running = $0.state { true } else { false } }),
              ContinuousClock.now < end {
            try? await Task.sleep(for: .milliseconds(25))
        }
    }

    /// Hides the first-launch screen until the app is started again.
    public func continueWithoutAccess() { continuedWithoutAccess = true }

    /// Runs hello, builds the modules and asks for the access state.
    public func start() async {
        // A window opened again must not start over: that would drop the modules and any run.
        guard !started else { return }
        started = true
        state = .launching
        do {
            let h = try await client.hello()
            engineVersion = h.version
            if !h.logPath.isEmpty { logPath = h.logPath }
            let offered = (h.modules ?? []).filter { !$0.id.isEmpty }
            let list = offered.isEmpty
                ? [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out files that are safe to remove.")]
                : offered
            modules = list.map {
                ModuleModel(id: $0.id, title: $0.title.isEmpty ? $0.id : $0.title, summary: $0.summary,
                            groups: $0.groups, client: client, now: now, preferences: preferences,
                            supportsPermanentDelete: h.capabilities.contains("delete-permanently"))
            }
            for m in modules { m.logPath = logPath }
            capabilities = h.capabilities
            memory = h.capabilities.contains("memory")
                ? MemoryModel(client: client, now: now, ticker: memoryTicker) : nil
            startup = h.capabilities.contains("startup") ? StartupModel(client: client, now: now) : nil
            if selectedModule == nil { selectedModuleID = modules.first?.id }
            watchExits()
            state = .ready
            await recheckAccess()
        } catch let e as EngineError {
            if case .protocolMismatch = e {
                started = false
                state = .failed(message: "This app and its engine do not match. Reinstall Preen to fix this.")
            } else {
                started = false
                state = .failed(message: "Preen could not start its engine. \(Self.describe(e))")
            }
        } catch {
            started = false
            state = .failed(message: "Preen could not start its engine. \(error.localizedDescription)")
        }
    }

    /// Asks the engine again. Call it when the app comes to the front.
    public func recheckAccess() async {
        do {
            let call = try await client.status()
            for try await ev in call.events {
                if case .status(let s) = ev {
                    access = switch s.fullDiskAccess {
                    case "granted": .granted
                    case "denied": .denied
                    default: .unknown
                    }
                    accessLocations = s.locations
                    if !s.logPath.isEmpty { logPath = s.logPath; for m in modules { m.logPath = s.logPath } }
                    return
                }
            }
            access = .unknown
        } catch {
            access = .unknown
        }
    }

    public func shutdown() async {
        watcher?.cancel()
        watcher = nil
        await client.stop()
    }

    private func watchExits() {
        watcher?.cancel()
        let stream = client.exits
        watcher = Task { [weak self] in
            for await e in stream { await self?.engineExited(e) }
        }
    }

    func engineExited(_ e: EngineExit) async {
        if e.requested { return }
        for m in modules { await m.engineDidExit(e) }
        memory?.engineDidExit(e)
        startup?.engineDidExit(e)
    }

    private static func describe(_ e: EngineError) -> String {
        switch e {
        case .launchFailed(let m): m
        case .engineExited(let x): x.bySignal ? "It was stopped by the system." : "It exited with status \(x.status)."
        case .engine(_, let m): m
        default: "\(e)"
        }
    }
}

import Foundation
import Observation

public enum FullDiskAccess: Equatable, Sendable { case granted, denied, unknown }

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
    public var selectedModuleID: String?
    /// Unknown until the engine answers, and when it cannot.
    public private(set) var access: FullDiskAccess = .unknown
    public private(set) var accessLocations: [StatusLocation] = []

    /// The person chose to go on without Full Disk Access. Kept in memory only.
    public private(set) var continuedWithoutAccess = false

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private var watcher: Task<Void, Never>?

    public init(client: any EngineService, now: @escaping @Sendable () -> Date = { Date() }) {
        self.client = client; self.now = now
    }

    public var selectedModule: ModuleModel? { modules.first { $0.id == selectedModuleID } }

    /// The screen the access state calls for. The view only reads it.
    public var accessScreen: AccessScreen {
        AccessGate.screen(access: access, locations: accessLocations, continued: continuedWithoutAccess)
    }

    /// Hides the first-launch screen until the app is started again.
    public func continueWithoutAccess() { continuedWithoutAccess = true }

    /// Runs hello, builds the modules and asks for the access state.
    public func start() async {
        state = .launching
        do {
            let h = try await client.hello()
            engineVersion = h.version
            let offered = (h.modules ?? []).filter { !$0.id.isEmpty }
            let list = offered.isEmpty
                ? [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out files that are safe to remove.")]
                : offered
            modules = list.map {
                ModuleModel(id: $0.id, title: $0.title.isEmpty ? $0.id : $0.title, summary: $0.summary,
                            groups: $0.groups, client: client, now: now)
            }
            if selectedModule == nil { selectedModuleID = modules.first?.id }
            watchExits()
            state = .ready
            await recheckAccess()
        } catch let e as EngineError {
            if case .protocolMismatch = e {
                state = .failed(message: "This app and its engine do not match. Reinstall Preen to fix this.")
            } else {
                state = .failed(message: "Preen could not start its engine. \(Self.describe(e))")
            }
        } catch {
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

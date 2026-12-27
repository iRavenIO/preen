import Foundation
import NetworkExtension
import SystemExtensions

/// What macOS says about the filter's own configuration.
public enum FilterConfig: Equatable, Sendable {
    /// None, or one that is off.
    case off
    case on
    /// macOS did not answer.
    case unknown
}

/// Why macOS did not change the filter's configuration.
public enum FilterError: Error, Equatable, Sendable, CaseIterable {
    /// The person said no, or a rule of the Mac forbids it.
    case notAllowed
    case invalid
    case stale
    case cannotRemove
    case internalFault
    case other
}

/// What the app needs of the network filter: its system extension and its configuration.
public protocol FilterService: Sendable {
    /// The app holds the extension.
    var isBundled: Bool { get }
    var inApplications: Bool { get }
    func installed() async -> MonitorInstall
    func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome
    func deactivate() async throws -> MonitorOutcome
    func configuration() async -> FilterConfig
    /// macOS asks the person the first time.
    func enable() async throws
    func disable() async throws
    /// One value each time the configuration changed, in System Settings too.
    func changes() -> AsyncStream<Void>
}

/// The real requests to macOS. It is the only file that uses the network extension
/// framework. Nothing here runs at launch.
/// app/Tools/check-sources.sh holds this file to that.
public struct SystemFilterService: FilterService {
    static let identifier = "dev.koushamad.preen.network"

    private let bundlePath: String
    private let appBuild: String
    var send: MonitorRequest.Send = MonitorRequest.macOS

    public init(bundle: Bundle = .main) {
        bundlePath = bundle.bundlePath
        appBuild = bundle.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? ""
    }

    public var isBundled: Bool {
        var folder: ObjCBool = false
        let path = bundlePath + "/Contents/Library/SystemExtensions/\(Self.identifier).systemextension"
        return FileManager.default.fileExists(atPath: path, isDirectory: &folder) && folder.boolValue
    }

    public var inApplications: Bool { HelperPlace.isApplications(bundlePath) }

    public func installed() async -> MonitorInstall {
        let delegate = MonitorRequest(appBuild: appBuild, send: send)
        let request = OSSystemExtensionRequest.propertiesRequest(forExtensionWithIdentifier: Self.identifier, queue: MonitorRequest.queue)
        return (try? await delegate.submit(request))?.install ?? .unknown
    }

    public func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome {
        let delegate = MonitorRequest(appBuild: appBuild, send: send, needsApproval: needsApproval)
        let request = OSSystemExtensionRequest.activationRequest(forExtensionWithIdentifier: Self.identifier, queue: MonitorRequest.queue)
        return try await delegate.submit(request).outcome
    }

    public func deactivate() async throws -> MonitorOutcome {
        let delegate = MonitorRequest(appBuild: appBuild, send: send)
        let request = OSSystemExtensionRequest.deactivationRequest(forExtensionWithIdentifier: Self.identifier, queue: MonitorRequest.queue)
        return try await delegate.submit(request).outcome
    }

    @MainActor
    public func configuration() async -> FilterConfig {
        let manager = NEFilterManager.shared()
        do { try await manager.loadFromPreferences() } catch { return .unknown }
        return manager.providerConfiguration != nil && manager.isEnabled ? .on : .off
    }

    @MainActor
    public func enable() async throws {
        do {
            let manager = NEFilterManager.shared()
            try await manager.loadFromPreferences()
            let provider = NEFilterProviderConfiguration()
            provider.filterSockets = true
            provider.filterPackets = false
            provider.filterDataProviderBundleIdentifier = Self.identifier
            manager.providerConfiguration = provider
            manager.localizedDescription = "Preen"
            manager.isEnabled = true
            try await manager.saveToPreferences()
        } catch { throw Self.filterError(for: error) }
    }

    @MainActor
    public func disable() async throws {
        do {
            let manager = NEFilterManager.shared()
            try await manager.loadFromPreferences()
            guard manager.providerConfiguration != nil, manager.isEnabled else { return }
            manager.isEnabled = false
            try await manager.saveToPreferences()
        } catch { throw Self.filterError(for: error) }
    }

    public func changes() -> AsyncStream<Void> {
        AsyncStream { continuation in
            let task = Task {
                for await _ in NotificationCenter.default.notifications(named: .NEFilterConfigurationDidChange).map({ _ in () }) {
                    continuation.yield(())
                }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    /// The error of a failed change, by its code. The codes are those of NEFilterManagerError.
    static func filterError(for error: Error) -> FilterError {
        let ns = error as NSError
        guard ns.domain == NEFilterErrorDomain else { return .other }
        switch ns.code {
        case 1: return .invalid
        case 3: return .stale
        case 4: return .cannotRemove
        case 5: return .notAllowed
        case 6: return .internalFault
        default: return .other
        }
    }
}

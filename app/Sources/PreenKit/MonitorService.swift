import Foundation
import SystemExtensions

/// What macOS says about the monitor's system extension.
public enum MonitorInstall: Equatable, Sendable {
    case none
    case waitingForApproval
    case enabled(build: String)
    /// The person turned it off in System Settings.
    case disabled
    case uninstalling
    /// macOS did not answer.
    case unknown
}

/// How an activation or a deactivation ended.
public enum MonitorOutcome: Equatable, Sendable {
    case done
    /// macOS finishes only after a restart.
    case afterRestart
}

/// Why macOS did not do it.
public enum MonitorError: Error, Equatable, Sendable, CaseIterable {
    case missingEntitlement
    case wrongPlace
    case notFound
    case missingIdentifier
    case duplicate
    case unknownCategory
    case badSignature
    case invalid
    case forbidden
    case cancelled
    case superseded
    case needsAuthorization
    /// The extension that is there is newer than this app's.
    case newerInstalled
    case other
}

/// One entry macOS lists for the monitor. During a replacement there are more than one.
public struct MonitorEntry: Equatable, Sendable {
    public let build: String
    public let enabled: Bool
    public let awaitingApproval: Bool
    public let uninstalling: Bool
    public init(build: String, enabled: Bool = false, awaitingApproval: Bool = false, uninstalling: Bool = false) {
        self.build = build; self.enabled = enabled; self.awaitingApproval = awaitingApproval; self.uninstalling = uninstalling
    }
}

public enum MonitorRules {
    /// A build as a number: "00000010" is after "00000009". Nil for anything else.
    static func number(_ build: String) -> UInt64? { UInt64(build) }

    /// Our extension replaces one with an equal or a lower build. A build that cannot be read is kept.
    public static func replaces(ours: String, theirs: String) -> Bool {
        guard let o = number(ours), let t = number(theirs) else { return false }
        return o >= t
    }

    public static func isOlder(_ build: String, than other: String) -> Bool {
        guard let a = number(build), let b = number(other) else { return false }
        return a < b
    }

    /// The one answer for all entries: the enabled one with the highest build wins, and one that is
    /// being uninstalled counts only when nothing else is there.
    public static func install(_ entries: [MonitorEntry]) -> MonitorInstall {
        let staying = entries.filter { !$0.uninstalling }
        if staying.isEmpty { return entries.isEmpty ? .none : .uninstalling }
        let newest = staying.filter(\.enabled).max { (number($0.build) ?? 0) < (number($1.build) ?? 0) }
        if let newest { return .enabled(build: newest.build) }
        return staying.contains { $0.awaitingApproval } ? .waitingForApproval : .disabled
    }
}

/// What the app needs of the monitor's system extension.
public protocol MonitorService: Sendable {
    /// The app holds the extension.
    var isBundled: Bool { get }
    /// Preen.app is directly in /Applications. macOS activates an extension from nowhere else.
    var inApplications: Bool { get }
    func installed() async -> MonitorInstall
    /// `needsApproval` is called when the person has to allow it; the call ends when macOS has finished.
    func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome
    func deactivate() async throws -> MonitorOutcome
}

/// The real requests to macOS. It is the only file that uses the system extension
/// framework, and it asks for the one identifier below. Nothing here runs at launch.
/// app/Tools/check-sources.sh holds this file to that.
public struct SystemMonitorService: MonitorService {
    static let identifier = "dev.koushamad.preen.monitor"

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

    /// The error of a failed request, by its code.
    static func error(for error: Error) -> MonitorError {
        let ns = error as NSError
        guard ns.domain == OSSystemExtensionErrorDomain, let code = OSSystemExtensionError.Code(rawValue: ns.code) else { return .other }
        switch code {
        case .unknown: return .other
        case .missingEntitlement: return .missingEntitlement
        case .unsupportedParentBundleLocation: return .wrongPlace
        case .extensionNotFound: return .notFound
        case .extensionMissingIdentifier: return .missingIdentifier
        case .duplicateExtensionIdentifer: return .duplicate
        case .unknownExtensionCategory: return .unknownCategory
        case .codeSignatureInvalid: return .badSignature
        case .validationFailed: return .invalid
        case .forbiddenBySystemPolicy: return .forbidden
        case .requestCanceled: return .cancelled
        case .requestSuperseded: return .superseded
        case .authorizationRequired: return .needsAuthorization
        @unknown default: return .other
        }
    }
}

/// The delegate of one request, for the monitor and the network filter alike. It holds itself until the answer came, because the
/// request does not hold it, and it answers once however many methods macOS calls.
final class MonitorRequest: NSObject, OSSystemExtensionRequestDelegate, @unchecked Sendable {
    static let queue = DispatchQueue(label: "dev.koushamad.preen.monitor-service")

    struct Answer: Sendable {
        var outcome: MonitorOutcome = .done
        var install: MonitorInstall = .none
    }

    private let appBuild: String
    private let needsApproval: (@Sendable () -> Void)?
    private let lock = NSLock()
    private var done: CheckedContinuation<Answer, Error>?
    private var keep: MonitorRequest?
    private var keptNewer = false
    /// How a request is handed to macOS. A test puts its own in and answers the delegate itself.
    typealias Send = @Sendable (OSSystemExtensionRequest) -> Void
    static let macOS: Send = { OSSystemExtensionManager.shared.submitRequest($0) }
    private let send: Send

    init(appBuild: String, send: @escaping Send = MonitorRequest.macOS, needsApproval: (@Sendable () -> Void)? = nil) {
        self.send = send
        self.appBuild = appBuild
        self.needsApproval = needsApproval
    }

    func submit(_ request: OSSystemExtensionRequest) async throws -> Answer {
        try await withCheckedThrowingContinuation { (waiting: CheckedContinuation<Answer, Error>) in
            lock.withLock { done = waiting; keep = self }
            request.delegate = self
            send(request)
        }
    }

    private func finish(_ result: Result<Answer, Error>) {
        let waiting: CheckedContinuation<Answer, Error>? = lock.withLock {
            defer { done = nil; keep = nil }
            return done
        }
        waiting?.resume(with: result)
    }

    func request(_ request: OSSystemExtensionRequest, actionForReplacingExtension existing: OSSystemExtensionProperties,
                 withExtension ext: OSSystemExtensionProperties) -> OSSystemExtensionRequest.ReplacementAction {
        if MonitorRules.replaces(ours: ext.bundleVersion, theirs: existing.bundleVersion) { return .replace }
        lock.withLock { keptNewer = true }
        return .cancel
    }

    func requestNeedsUserApproval(_ request: OSSystemExtensionRequest) { needsApproval?() }

    func request(_ request: OSSystemExtensionRequest, didFinishWithResult result: OSSystemExtensionRequest.Result) {
        finish(.success(Answer(outcome: result == .willCompleteAfterReboot ? .afterRestart : .done)))
    }

    func request(_ request: OSSystemExtensionRequest, didFailWithError error: Error) {
        let newer = lock.withLock { keptNewer }
        finish(.failure(newer ? MonitorError.newerInstalled : SystemMonitorService.error(for: error)))
    }

    func request(_ request: OSSystemExtensionRequest, foundProperties properties: [OSSystemExtensionProperties]) {
        let entries = properties.map {
            MonitorEntry(build: $0.bundleVersion, enabled: $0.isEnabled, awaitingApproval: $0.isAwaitingUserApproval,
                         uninstalling: $0.isUninstalling)
        }
        finish(.success(Answer(install: MonitorRules.install(entries))))
    }
}

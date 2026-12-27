import ServiceManagement

/// What the app needs of the registration of the root helper.
public protocol HelperService: Sendable {
    var status: HelperServiceStatus { get }
    /// Registers the helper. The first call can fail with "needs approval".
    func register() throws
    /// Unregisters the helper and returns when macOS has finished.
    func unregister() async throws
}

/// The real registration with macOS. It is the only file that asks
/// service management for a daemon, and it uses the one plist name below. Nothing here
/// runs at launch: the model calls it when the person presses a button, and to
/// read the status. app/Tools/check-sources.sh holds this file to that.
public struct SystemHelperService: HelperService {
    /// The launchd plist inside the app bundle, `Contents/Library/LaunchDaemons`.
    static let plistName = "dev.koushamad.preen.helper.plist"

    public init() {}

    public var status: HelperServiceStatus {
        switch SMAppService.daemon(plistName: Self.plistName).status {
        case .notRegistered: return .notRegistered
        case .enabled: return .enabled
        case .requiresApproval: return .requiresApproval
        case .notFound: return .notFound
        @unknown default: return .notFound
        }
    }

    public func register() throws {
        try SMAppService.daemon(plistName: Self.plistName).register()
    }

    public func unregister() async throws {
        try await withCheckedThrowingContinuation { (done: CheckedContinuation<Void, Error>) in
            SMAppService.daemon(plistName: Self.plistName).unregister(completionHandler: { error in
                if let error { done.resume(throwing: error) } else { done.resume() }
            })
        }
    }
}

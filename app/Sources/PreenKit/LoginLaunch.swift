import ServiceManagement

/// Preen's own login item: the app itself, through Apple's call for "this app
/// at login". It is separate from the root helper and needs no password.
/// app/Tools/check-sources.sh allows only `SMAppService.mainApp` in this file.
@MainActor
public struct MainAppLoginLaunch: LoginLaunchService {
    public init() {}

    public var state: LoginLaunchState {
        switch SMAppService.mainApp.status {
        case .enabled: return .on
        case .requiresApproval: return .needsApproval
        default: return .off
        }
    }

    public func turnOn() throws { try SMAppService.mainApp.register() }
    public func turnOff() throws { try SMAppService.mainApp.unregister() }
}

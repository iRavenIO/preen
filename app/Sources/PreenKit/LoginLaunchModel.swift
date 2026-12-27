import Foundation
import Observation

/// What macOS says about Preen's login item.
public enum LoginLaunchState: Equatable, Sendable {
    case on
    case off
    /// Registered, but the person has to allow it in Login Items.
    case needsApproval
}

/// The calls on Preen's login item. The real one is `MainAppLoginLaunch`; a
/// test uses a fake and never changes the Mac.
@MainActor
public protocol LoginLaunchService {
    var state: LoginLaunchState { get }
    func turnOn() throws
    func turnOff() throws
}

/// The words about opening at login.
public enum LoginLaunchText {
    public static let title = "Open Preen at login"
    public static let detail = "At login only Preen's menu bar item opens, not its window."
    public static let needsApproval = "macOS needs you to allow Preen in Login Items."
    public static let openLoginItems = "Open Login Items"
    public static let couldNotTurnOn = "macOS did not turn on opening at login."
    public static let couldNotTurnOff = "macOS did not turn off opening at login."
}

/// Preen opens at login. It is turned on once, the first time Preen runs from
/// Applications; after that only the person's own choice changes it.
@MainActor
@Observable
public final class LoginLaunchModel {
    public private(set) var state: LoginLaunchState
    /// A quiet line when macOS refused the last change, or nil.
    public private(set) var problem: String?

    @ObservationIgnored private let service: any LoginLaunchService

    public init(service: any LoginLaunchService) {
        self.service = service
        state = service.state
    }

    /// The switch: on while registered, also while macOS waits for approval.
    public var isOn: Bool { state != .off }

    /// Reads the state from macOS again.
    public func refresh() { state = service.state }

    /// Turns opening at login on or off, then reads back what macOS did.
    public func set(_ on: Bool) {
        problem = nil
        do {
            if on { try service.turnOn() } else { try service.turnOff() }
        } catch {
            problem = on ? LoginLaunchText.couldNotTurnOn : LoginLaunchText.couldNotTurnOff
        }
        refresh()
    }

    /// Turns it on the first time Preen runs from Applications, and never again
    /// by itself: a person who turned it off keeps it off.
    public func turnOnOnce(preferences: Preferences, installed: Bool) {
        guard installed, !preferences.loginLaunchOffered else { return }
        preferences.loginLaunchOffered = true
        if state == .off { set(true) }
    }

    /// How long after the Mac started a launch still counts as the login launch.
    public static let loginWindow: TimeInterval = 120

    /// A launch by the login item: it is on and the Mac started a moment ago.
    /// macOS gives the app no plainer sign that it was opened at login.
    public static func isLoginLaunch(uptime: TimeInterval, state: LoginLaunchState) -> Bool {
        state == .on && uptime < loginWindow
    }
}

import Foundation
import LocalAuthentication

/// What the check of the Mac's owner said.
public enum OwnerCheckResult: Sendable, Equatable {
    case approved
    /// The person failed the check.
    case refused
    /// The person closed the check, or the system did.
    case cancelled
    /// The Mac offers no method (no login password is set).
    case unavailable

    /// The quiet line for a result that stops the request; nil when approved.
    public var line: String? {
        switch self {
        case .approved: nil
        case .refused, .cancelled: OwnerText.notApproved
        case .unavailable: OwnerText.unavailable
        }
    }
}

/// The words of the owner check (design phase 1, section 1).
public enum OwnerText {
    public static let notApproved = "Not approved. Nothing changed."
    public static let unavailable = "This Mac has no login password, so Preen cannot confirm it is you."

    /// Reason lines: they name the action in plain words.
    public static func removalOf(_ count: Int) -> String {
        "remove \(count == 1 ? "1 item" : "\(count) items") as administrator"
    }
    public static let removeSystemItems = "remove system items as administrator"
    public static func removeStartupItems(_ count: Int) -> String {
        "remove \(count == 1 ? "1 startup item" : "\(count) startup items") as administrator"
    }
    public static let changeStartup = "change a startup item as administrator"
    public static let restoreItem = "put a file back as administrator"
    public static let freeMemory = "free memory as administrator"
    public static let resetBackgroundItems = "reset the background items list"
    public static let firewallOn = "turn the firewall on"
    public static let firewallOff = "turn the firewall off"
    public static let firewallAdd = "add a firewall rule"
    public static let firewallRemove = "remove a firewall rule"
    public static let firewallList = "change a firewall list"
    public static let firewallListAdd = "add a firewall list"
    public static let firewallListRemove = "remove a firewall list"
    public static let firewallCategory = "change the firewall lists of a category"
    public static let firewallRule = "turn a firewall rule on or off"
    public static let firewallAllowFor = "allow a blocked site for a while"
}

/// Asks the person to prove they own this Mac. The window asks it after the
/// confirmation and before it sends a request that the root helper acts on.
public protocol OwnerCheck: Sendable {
    /// `reason` names the action in plain words, for example "reset the background items list".
    func confirm(reason: String) async -> OwnerCheckResult
}

/// The check of the Mac: Touch ID, with the login password as the fallback.
public struct LocalOwnerCheck: OwnerCheck {
    public init() {}

    public func confirm(reason: String) async -> OwnerCheckResult {
        let context = LAContext()
        var error: NSError?
        guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: &error) else {
            return Self.result(for: error)
        }
        do {
            let ok = try await context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason)
            return ok ? .approved : .refused
        } catch {
            return Self.result(for: error)
        }
    }

    static func result(for error: Error?) -> OwnerCheckResult {
        guard let la = error as? LAError else { return .unavailable }
        switch la.code {
        case .userCancel, .systemCancel, .appCancel: return .cancelled
        case .passcodeNotSet, .biometryNotAvailable, .biometryNotEnrolled, .notInteractive: return .unavailable
        default: return .refused
        }
    }
}

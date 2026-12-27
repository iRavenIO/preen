/// The buttons of the row on the Protection page.
public enum MonitorButton: Equatable, Sendable, CaseIterable {
    case turnOn, turnOff, openExtensions, openFullDiskAccess, scan, installHelper

    public var title: String {
        switch self {
        case .turnOn: "Turn On"
        case .turnOff: "Turn Off"
        case .openExtensions, .openFullDiskAccess: "Open System Settings"
        case .scan: "Scan"
        case .installHelper: "Install Helper"
        }
    }

    /// Read aloud in place of the title, which says too little away from its row.
    public var label: String {
        switch self {
        case .turnOn: "Turn on real-time protection"
        case .turnOff: "Turn off real-time protection"
        case .openExtensions: "Open System Settings to allow Preen Monitor"
        case .openFullDiskAccess: "Open System Settings to give Preen Monitor Full Disk Access"
        case .scan: "Scan for changes that were not checked"
        case .installHelper: "Install Preen's helper for real-time protection"
        }
    }
}

/// What the row shows for one state.
public struct MonitorRow: Equatable, Sendable {
    public static let title = "Real-time protection"
    /// The card before Turn On: both approvals happen outside Preen, so the person is told of them first.
    public static let cardText = "Preen checks programs before they start and files when they change. Known "
        + "malware does not start. With it, the Agents log also shows programs that run only for a moment, and the files they change. "
        + "macOS will ask you twice: to allow Preen Monitor, and to give it Full Disk Access."
    public static let cancelTitle = "Cancel"

    public var line: String
    public var buttons: [MonitorButton]
    /// Only for a person who believes to be protected and is not.
    public var warning: Bool
    public var enabled: Bool

    public init(state: MonitorState, busy: Bool = false) {
        // The title of the row says what it is about, so its line says only the state.
        line = switch state {
        case .on: "On"
        case .off: "Off"
        case .starting: "Starting"
        case .stopped: "Stopped. Your Mac is not being watched."
        default: MonitorText.line(state)
        }
        warning = state == .stopped
        enabled = !busy
        buttons = switch state {
        case .off: [.turnOn]
        case .waitingForApproval: [.openExtensions, .turnOff]
        case .needsAccess: [.openFullDiskAccess, .turnOff]
        case .starting, .on: [.turnOff]
        case .missed: [.scan, .turnOff]
        // Nothing is watched, so there is nothing to turn off. Once it is on again, Turn Off is back.
        case .stopped: [.turnOn]
        case .needsHelper: [.installHelper]
        case .notBundled, .notInApplications, .afterRestart: []
        }
    }
}

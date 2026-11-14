import Foundation

/// Which screen the Full Disk Access state calls for.
public enum AccessScreen: Equatable, Sendable {
    case none
    /// The first-launch screen, with the titles of the folders that cannot be read.
    case firstLaunch(unreadable: [String])
}

public enum AccessGate {
    /// The first-launch screen shows only when access is denied and the person
    /// has not chosen to continue. Granted and unknown never show it.
    public static func screen(access: FullDiskAccess, locations: [StatusLocation], continued: Bool) -> AccessScreen {
        guard access == .denied, !continued else { return .none }
        let titles = locations.filter { $0.state == "not readable" }.map { $0.title.isEmpty ? $0.id : $0.title }
        return .firstLaunch(unreadable: titles)
    }
}

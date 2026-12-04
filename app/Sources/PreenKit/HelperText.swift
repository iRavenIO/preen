import Foundation

/// What a button in the helper section of Settings does.
public enum HelperAction: Equatable, Sendable {
    case install
    case openLoginItems
    case reinstall
    case remove

    public var title: String {
        switch self {
        case .install: return HelperText.installButton
        case .openLoginItems: return HelperText.openLoginItemsButton
        case .reinstall: return HelperText.reinstallButton
        case .remove: return HelperText.removeButton
        }
    }
}

/// The words of the helper section of Settings. The texts of the states are
/// those of the root helper design, section 11, word for word.
public enum HelperText {
    public static let sectionTitle = "Administrator helper"

    public static let installButton = "Install Helper"
    public static let openLoginItemsButton = "Open Login Items Settings"
    public static let removeButton = "Remove Helper"
    public static let reinstallButton = "Reinstall Helper"

    public static let notInstalled = "Some of the Mac's files belong to the system: its caches and logs, apps installed for all users, and what removed apps left behind. Preen can scan and clean them with a helper that runs as administrator. macOS asks you to allow it once, with an administrator password. After that Preen does not ask again. Every clean still shows you what it will do first, and everything it moves goes to your Trash."
    public static let needsApproval = "macOS is waiting for you to allow Preen's helper. In Login Items, under Allow in the Background, switch Preen on. macOS will ask for an administrator password."
    public static let ready = "The helper is on. It runs only while Preen needs it."
    public static let updating = "Preen updated its helper to match this version."
    public static let unsigned = "This copy of Preen is not signed by its developer, so macOS will not run its helper."
    public static let wrongPlace = "macOS starts the helper only for Preen in the Applications folder. Move Preen there and open it again."
    public static let olderThanBefore = "A newer Preen ran on this Mac before. The helper does not work with an older one. Install the newer version."
    public static let notAdmin = "The helper works only for an administrator of this Mac."
    public static let noAnswer = "The helper did not start. Press Reinstall Helper. If it still does not start, restart the Mac."
    public static let starting = "Starting the helper."

    public static let removeTitle = "Remove Preen's helper?"
    public static let removeMessage = "System caches, system logs and the files apps left in the system Library will no longer be scanned or cleaned until you install it again."

    /// What to do first, then the system's own reason as a second sentence.
    public static func installFailed(_ reason: String) -> String {
        "macOS did not install the helper. Open Login Items in System Settings, switch Preen on under Allow in the Background, then press the button again. macOS said: \(reason)"
    }
    public static func removeFailed(_ reason: String) -> String { "macOS did not remove the helper. \(reason)" }

    /// The text and the buttons of one state. `canRemove` says a registration exists,
    /// which the wrong-place state needs to offer Remove (design 7.6).
    public struct Row: Equatable, Sendable {
        public let text: String
        public let actions: [HelperAction]
        /// A spinner shows instead of a button.
        public let spinning: Bool
    }

    public static func row(_ state: HelperState, canRemove: Bool) -> Row {
        switch state {
        case .notInstalled: return Row(text: notInstalled, actions: [.install], spinning: false)
        case .needsApproval: return Row(text: needsApproval, actions: [.openLoginItems], spinning: false)
        case .ready: return Row(text: ready, actions: [.remove], spinning: false)
        case .updating: return Row(text: updating, actions: [], spinning: true)
        case .unsigned: return Row(text: unsigned, actions: [], spinning: false)
        case .wrongPlace: return Row(text: wrongPlace, actions: canRemove ? [.remove] : [], spinning: false)
        case .olderThanBefore: return Row(text: olderThanBefore, actions: canRemove ? [.remove] : [], spinning: false)
        case .notAdmin: return Row(text: notAdmin, actions: [], spinning: false)
        case .noAnswer: return Row(text: noAnswer, actions: [.reinstall, .remove], spinning: false)
        case .starting: return Row(text: starting, actions: [], spinning: true)
        }
    }

    /// The access lines of design section 8, from what `hello` reports. The helper's
    /// own answer is all they hold: the app's access is not part of `hello`.
    public static func accessLines(_ access: HelperHello.Access) -> [String] {
        [
            "Helper: Full Disk Access \(fullDiskAccess(access))",
            "Can open your Trash folder: \(folder(access.trash))",
            "Can open the privacy database folder: \(folder(access.tcc))",
        ]
    }

    /// On when it could open both folders, off when it was refused one, else unknown.
    static func fullDiskAccess(_ access: HelperHello.Access) -> String {
        if access.trash == "no" || access.tcc == "no" { return "off" }
        if access.trash == "yes" && access.tcc == "yes" { return "on" }
        return "unknown"
    }

    private static func folder(_ answer: String) -> String {
        switch answer {
        case "yes": return "yes"
        case "no": return "no"
        default: return "not known"
        }
    }
}

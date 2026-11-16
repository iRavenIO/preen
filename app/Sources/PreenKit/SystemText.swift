import Foundation

/// The words for system items: files that Preen's administrator helper finds and moves.
/// The texts of the confirmation, the group and the limit are those of the root helper
/// design, section 11, word for word.
public enum SystemText {
    /// The quiet label on a system item in a list.
    public static let label = "System"
    /// A group of system files while the helper is not ready.
    public static let needsHelper = "These are system files. Preen needs its helper to scan them."
    public static let setUp = "Set Up"
    /// One clean can move at most 300 items or 64 GB as administrator.
    public static let tooLarge = "Select fewer system items: one clean can move at most 300 items or 64 GB as administrator."
    /// A system item that failed and may have been moved.
    public static let couldNotConfirm = "Preen could not confirm this. Look in the log."
    /// A group whose system scan stopped part way.
    public static let incomplete = "Preen could not scan every system place. This is what it found."
    /// A system item of a group whose scan stopped part way.
    public static let incompleteItem = "The system scan stopped before it ended. Scan again to clean this."
    /// System items next to apps or a permanent delete.
    public static let noMix = "System items cannot be cleaned in the same clean as apps or a permanent delete. Untick the system items, or untick the apps and the permanent delete, and clean again."
    public static let disclosure = "What will happen"
    public static let restoreNote = "Preen can restore them; the Finder's Put Back cannot."

    /// "As administrator: 2 items, 12.3 kB. They go to your Trash. Preen can restore them; the Finder's Put Back cannot."
    public static func rootPart(items: Int, bytes: Int64) -> String {
        "As administrator: \(items == 1 ? "1 item" : "\(items) items"), \(SizeText.format(bytes)). They go to your Trash. \(restoreNote)"
    }

    /// "Put <name> back in <folder>?"
    public static func restoreQuestion(name: String, folder: String) -> String { "Put \(name) back in \(folder)?" }
    public static let restoreButton = "Restore"
}

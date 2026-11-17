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
    /// The person's plan and the helper's plan did not agree: nothing ran.
    public static func planMismatch(detail: String) -> String {
        let base = "Nothing was removed. What the apps need and what the administrator was asked to move did not agree. Scan again and choose again."
        return ResultText.isSentence(detail) ? "\(base) \(ResultText.sentence(fromDetail: detail))" : base
    }
    public static let restoreNote = "Preen can restore them; the Finder's Put Back cannot."

    /// "As administrator: 2 items, 12.3 kB. They go to your Trash. Preen can restore them; the Finder's Put Back cannot."
    public static func rootPart(items: Int, bytes: Int64) -> String {
        "As administrator: \(items == 1 ? "1 item" : "\(items) items"), \(SizeText.format(bytes)). They go to your Trash. \(restoreNote)"
    }

    /// "Put <name> back in <folder>?"
    public static func restoreQuestion(name: String, folder: String) -> String { "Put \(name) back in \(folder)?" }
    public static let restoreButton = "Restore"

    // MARK: Restore

    public static let restoreCancel = "Cancel"
    public static let restoreClose = "Close"
    public static let restoreDone = "Put back"
    public static let restoreBusy = "Preen's helper is busy. Try again in a moment."
    public static let restoreNoHelper = "Preen's helper is not ready, so nothing was put back."
    public static let restoreUnclear = "Preen could not confirm this. Look in the log."
    public static let restoreAttributes = "Its extended attributes are not put back."

    /// Why a restore is refused or failed, in plain words. A reason with no sentence here is worded by the table of results.
    public static func restoreWhy(reason: String, detail: String) -> String {
        switch reason {
        case "busy": return restoreBusy
        case "place-taken": return "Something is already in its old place, so it was not put back."
        case "already-restored": return "It was put back before."
        case "not-restorable": return "Preen cannot put this back."
        case "no-record", "unknown-move", "not-yours": return "Preen has no record of this move that it can use, so it cannot put this back."
        case "no-space": return "There is not enough free space to put it back."
        case "no-helper": return restoreNoHelper
        case "no-answer", "bad-reply", "unfinished", "interrupted", "": return restoreUnclear
        default:
            let text = ResultText.text(reason: reason, detail: detail)
            return text.isEmpty ? restoreUnclear : text
        }
    }
}

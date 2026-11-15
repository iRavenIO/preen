import Foundation

/// The sentences for the reasons the engine sends with the result of one
/// item. One table: a reason that is not in it is shown as its code, so a
/// reason added to the engine is never hidden. The engine decides every
/// reason; these only word them.
public enum ResultText {
    /// Reason code to sentence. The codes are those of the executor
    /// (core/executor/executor.go and command.go). A test lists them.
    public static let sentences: [String: String] = [
        "cancelled": "The run was cancelled before this item.",
        "link": "It is a link, which Preen never follows, so it was left alone.",
        "gone": "It was already gone, so nothing was moved for it.",
        "protected": "This path is protected, so Preen never touches it.",
        "changed": "It changed after the scan, so Preen left it alone. Scan again.",
        "other-device": "It is on another volume than the one it was found on, so Preen left it alone.",
        "owner-running": "Its app is running. Quit the app, then clean again.",
        "owner-unknown": "Preen could not tell whether its app is running, so it was left alone.",
        "policy": "The rules do not allow this item to be removed this way, so it was left alone.",
        "recycle-failed": "macOS did not move it.",
        "trash-failed": "Moving it to the Trash failed, so it stays where it was. Preen never deletes an item instead.",
        "changed-during-trash": "It changed while it was moved to the Trash, so Preen stopped. Look in the Trash, then scan again.",
        "log-failed": "The operations log could not be written, so nothing was done for this item.",
        "open-failed": "Preen could not open it safely, so it was left alone.",
        "panic": "Preen met an internal error on this item. The operations log has what was done.",
        "ignored": "It is on the ignore list, so it was left alone.",
        "unverified": "It was moved to the Trash, but Preen was not allowed to look at it there to check it.",
        "incomplete": "Part of it could not be read or removed, so some of it is still there.",
        "not-removable": "You cannot remove all of it alone (some of it is locked or owned by someone else), so nothing of it was deleted.",
        "remove-failed": "It could not be removed, so it is still there.",
        "app-installed": "An app with this id is installed now, so this is not a leftover.",
        "app-unknown": "Preen could not ask macOS whether this app is installed, so the data was left alone. Try again.",
        "app-incomplete": "Part of this app's data was not moved, so the app itself was left in place and still starts. Fix the cause and clean again.",
        "needs-admin": "Preen cannot move this app by itself. Move it to the Trash in Finder.",
        "system-extension": "This app holds a system extension. Remove it in Finder, so that macOS removes the extension too.",
        "no-id": "This app has no bundle id, so its data cannot be told from other data. Move it to the Trash in Finder.",
        "bundle-unknown": "Preen could not look inside this app. Scan again, or move it to the Trash in Finder.",
        "command-failed": "The tool's command failed.",
        "command-timeout": "The tool's command took too long and was stopped.",
        "command-no-effect": "The tool's command ended, but the item is still there.",
        "command-mismatch": "The command is not the one the catalogue allows, so it was not run.",
        "locate-mismatch": "The tool found something other than what was scanned, so nothing was run.",
        "locate-failed": "Preen could not find the item again, so nothing was run.",
        "tool-missing": "The tool that removes this item was not found, so nothing was run.",
        "owner-not-running": "The app that owns this item must be running for its tool to work. Open it, then clean again.",
    ]

    /// An engine remark as a sentence: first letter up, a full stop at the end.
    public static func sentence(fromDetail d: String) -> String {
        guard let f = d.first else { return d }
        let s = f.uppercased() + d.dropFirst()
        return s.hasSuffix(".") ? s : s + "."
    }

    /// The sentence for a reason, or nil for a code the table does not know.
    public static func sentence(_ reason: String) -> String? { sentences[reason] }

    /// What a result row says: the sentence for the reason, with the engine's
    /// remark after it in brackets; for a code the table lacks, the code and
    /// the remark; for no reason, the remark alone.
    public static func text(reason: String, detail: String) -> String {
        if reason.isEmpty { return detail }
        // The engine's own words for a part left because its app was not uninstalled.
        if reason == "app-incomplete", !detail.isEmpty { return Self.sentence(fromDetail: detail) }
        if reason == "recycle-failed" { return detail.isEmpty ? sentences[reason]! : "macOS did not move it: \(detail)" }
        guard let s = sentences[reason] else { return detail.isEmpty ? reason : "\(reason): \(detail)" }
        if detail.isEmpty { return s }
        let base = s.hasSuffix(".") ? String(s.dropLast()) : s
        return "\(base) (\(detail))"
    }
}

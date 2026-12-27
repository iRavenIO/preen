import Foundation

/// The sentences for the reasons the engine sends with the result of one
/// item. One table: a reason that is not in it is shown as its code, so a
/// reason added to the engine is never hidden. The engine decides every
/// reason; these only word them.
public enum ResultText {
    /// Reason code to sentence. The codes are those of the executor
    /// (core/executor/executor.go and command.go). A test lists them.
    public static let sentences: [String: String] = baseSentences.merging(FilesText.reasonSentences) { a, _ in a }

    private static let baseSentences: [String: String] = [
        // The run
        "cancelled": "The clean was stopped before it reached this item.",
        "link": "It is a link, which Preen never follows, so it was left alone.",
        "gone": "It was already gone, so nothing was moved.",
        "protected": "It is protected, so Preen never touches it.",
        "changed": "It changed after the scan, so Preen left it alone. Scan again.",
        "other-device": "It is on another disk than the one it was found on, so Preen left it alone.",
        "owner-running": "Its app is open, so this was left alone. Quit the app and clean again.",
        "owner-unknown": "Preen could not tell whether its app is open, so it was left alone.",
        "policy": "The rules do not allow this item to be removed this way, so it was left alone.",
        "recycle-failed": "macOS did not move it to the Trash, so it is still in place.",
        "trash-failed": "It could not go to the Trash, so it is still in place. Preen never deletes an item instead.",
        "changed-during-trash": "It changed while it went to the Trash, so Preen stopped. Look in the Trash, then scan again.",
        "log-failed": "Preen could not write its log, so nothing was done for this item.",
        "hot-journal": "Its database was not closed properly, so it was left alone.",
        "open-failed": "Preen could not open it safely, so it was left alone.",
        "panic": "Preen met an unexpected problem with this item. Its log shows what was done.",
        "ignored": "It is on the ignore list, so it was left alone.",
        "unverified": "It went to the Trash, but Preen was not allowed to look at it there to check it.",
        "incomplete": "Part of it could not be read or removed, so some of it is still there.",
        "not-removable": "Preen cannot remove all of it (some of it is locked or belongs to someone else), so nothing of it was deleted.",
        "remove-failed": "It could not be removed, so it is still there.",
        // System items
        "scan-incomplete": "The system scan stopped before it ended, so this item was not cleaned. Scan again.",
        "no-helper": "Preen's helper was not ready, so nothing was done for this item.",
        // Apps
        "app-installed": "An app with this ID is installed now, so this is not a leftover.",
        "app-unknown": "Preen could not ask macOS whether this app is installed, so the data was left alone. Try again.",
        "still-loaded": "macOS still has this startup item loaded, so Preen did not move its file.",
        "bundle-not-moved": "The app was not moved, so its files stay where they are.",
        "changed-to-trash": "It changed after the scan, so it went to the Trash and was not deleted.",
        "needs-helper": "An administrator must remove this app. Switch on Preen's helper, then scan again.",
        "app-stays": "The app could not be removed, so its files were left alone.",
        "stop-failed": "A program of this app could not be stopped, so nothing of the app was moved.",
        "app-management": "macOS did not let Preen move this app. Allow Preen under App Management in System Settings, Privacy and Security, then try again.",
        "app-incomplete": "Part of this app's data was not moved, so the app itself was left in place and still starts. Fix the cause and clean again.",
        "needs-admin": "macOS needs an administrator to remove this, so it was left alone.",
        "macos": "macOS keeps this app. It cannot be removed.",
        "other-person": "It belongs to another account on this Mac, so Preen leaves it alone.",
        "busy": "It is in use, so it was left alone. Close what uses it and clean again.",
        "bundle-refused": "The app is not uninstalled, so this file stays.",
        "startup-locked": "A startup item of this app cannot be switched off by Preen, so the app stays.",
        "unreadable": "Preen could not read the folders of this app, so it does not offer it.",
        "owner-unexpected": "The owner of this item is not the one Preen expected, so it was left alone.",
        "not-allowed": "The rules do not allow this item to be moved as administrator, so it was left alone.",
        "bad-reply": "Preen's helper sent something Preen does not understand, so it is not known what was done. Preen's log shows it.",
        "system-extension": "This app holds a system extension. Remove it in Finder, so that macOS removes the extension too.",
        "no-id": "This app has no app ID, so its data cannot be told from other data. Move it to the Trash in Finder.",
        "bundle-unknown": "Preen could not look inside this app. Scan again, or move it to the Trash in Finder.",
        "apple": "This is an Apple app. Preen never moves it.",
        "shared": "Other apps use this folder, so it stays unless you remove all of them in the same run.",
        "changed-app": "This app is not the one the scan saw, so it was left alone. Scan again.",
        "quit-refused": "Preen does not quit this app, so it was left alone.",
        "this-session": "It is part of what runs Preen or this session, so it was left alone.",
        "reset-left": "macOS took the request, but the permission is still listed.",
        "job-not-stopped": "Its background job could not be stopped, so nothing of it was moved.",
        // Tools
        "command-failed": "The tool's command failed. Part of the item may already be gone. Scan again to see what is left.",
        "command-timeout": "The tool's command took too long and was stopped.",
        "command-no-effect": "The tool's command ended, but the item is still there.",
        "command-mismatch": "The tool's command is not one Preen allows, so it was not run.",
        "locate-mismatch": "The tool found something other than what was scanned, so nothing was run.",
        "locate-failed": "Preen could not find the item again, so nothing was run.",
        "tool-missing": "The tool that removes this item was not found, so nothing was run.",
        "owner-not-running": "The app that owns this item must be open for its tool to work. Open it, then clean again.",
        // The plan
        "unknown-item": "It is not part of this scan any more, so it was left alone.",
        "partial": "Part of it could not be read, so it was left alone.",
        "needs-confirmation": "It needs a yes of its own, and none was given, so it was left alone.",
        "not-in-scope": "It belongs to a part that this clean does not cover, so it was left alone. Clean it on its own screen.",
        // A result that never came
        "no-result": "No result came back for this item. Preen's log shows what was done.",
        "not-run": "No result came back for this item. Preen's log shows what was done.",
    ]

    /// What is said for a code this table does not know.
    public static let unknownReason = "Preen has no sentence for this result. Its log has the details."

    /// The name of the app in the engine's remark for a running owner:
    /// "Mail is running" or "quit Xcode (running)". Nil when the remark has neither shape.
    static func ownerName(_ detail: String) -> String? {
        var d = detail
        if d.hasPrefix("quit ") {
            let rest = String(d.dropFirst("quit ".count))
            // The engine writes "quit NAME to clean (WHO is running)": the name may hold brackets itself.
            if let r = rest.range(of: " to clean (") { d = String(rest[..<r.lowerBound]) }
            else if let r = rest.range(of: " (") { d = String(rest[..<r.lowerBound]) }
            else { return nil }
        } else if d.hasSuffix(" is running") {
            d = String(d.dropLast(" is running".count))
            if d.hasSuffix(" to clean") { d = String(d.dropLast(" to clean".count)) }
        } else { return nil }
        return d.isEmpty ? nil : d
    }

    /// True for a remark that reads as a sentence, not as a code.
    static func isSentence(_ d: String) -> Bool { d.contains(" ") }

    /// The words for a reason, always: the sentence of the table, or for a code
    /// the table does not know a neutral sentence and the engine's remark
    /// when that is a sentence. A code is never shown.
    public static func words(reason: String, detail: String = "") -> String {
        if let s = sentences[reason] { return s }
        return isSentence(detail) ? "\(unknownReason) \(sentence(fromDetail: detail))" : unknownReason
    }

    /// An engine remark as a sentence: first letter up, a full stop at the end.
    public static func sentence(fromDetail d: String) -> String {
        guard let f = d.first else { return d }
        let s = f.uppercased() + d.dropFirst()
        return s.hasSuffix(".") ? s : s + "."
    }

    /// The sentence for a reason, or nil for a code the table does not know.
    public static func sentence(_ reason: String) -> String? { sentences[reason] }

    private static let restatingReasons: Set<String> = ["ignored", "bundle-refused", "busy", "needs-helper"]

    /// The short reason a list shows under an item when the same fact is told once elsewhere: the sentence of the
    /// table alone, with no remark of the engine after it. A code the table does not know keeps its remark.
    public static func short(reason: String, detail: String) -> String {
        if reason.isEmpty { return detail }
        if reason == "owner-running" || reason == "recycle-failed" || reason == "app-stays" || reason == "changed-to-trash" { return text(reason: reason, detail: detail) }
        if let f = FilesText.reason(reason, detail: detail) { return f }
        if let s = sentences[reason] { return s }
        return words(reason: reason, detail: detail)
    }

    /// "… 2 entries are left at the path; the first cause: permission denied", in plain words.
    static func stillThere(_ detail: String) -> String? {
        guard detail.hasSuffix("; the first cause: permission denied"),
              let m = detail.firstMatch(of: /(\d+) (?:entry is|entries are) left at the path/), let n = Int(m.1) else { return nil }
        let gone = detail.contains("cannot be put back") ? "Part of it was deleted and cannot be put back. " : ""
        return gone + (n == 1 ? "1 file is still there" : "\(n) files are still there") + ": macOS did not allow it."
    }

    /// What a result row says: the sentence for the reason, with the engine's
    /// remark after it in brackets; for no reason, the remark alone. A code
    /// the table does not know is never shown.
    public static func text(reason: String, detail: String) -> String {
        let detail = DisplayText.safe(detail)
        if reason.isEmpty { return detail }
        // The engine's own words for a part left because its app was not uninstalled.
        if reason == "app-incomplete", !detail.isEmpty { return Self.sentence(fromDetail: detail) }
        // The engine says why the app stayed (it was already gone, it could not be checked in the Trash): its words.
        if reason == "app-stays", isSentence(detail) { return Self.sentence(fromDetail: detail) }
        // Its words say why: it changed, or it could not be measured, or its app went to the Trash. In a dry run
        // they say what would happen.
        if reason == "changed-to-trash", isSentence(detail) { return Self.sentence(fromDetail: detail) }
        if reason == "owner-running" {
            guard let name = ownerName(detail) else { return sentences[reason]! }
            return "\(name) is open, so this was left alone. Quit \(name) and clean again."
        }
        // A delete macOS stopped part way: the count and the cause in plain words.
        if reason == "incomplete", let still = stillThere(detail) { return still }
        if reason == "recycle-failed", !detail.isEmpty { return "macOS did not move it to the Trash: \(detail)" }
        if let f = FilesText.reason(reason, detail: detail) { return f }
        guard let s = sentences[reason] else { return words(reason: reason, detail: detail) }
        // The engine's remark for these only says again what the sentence says.
        if restatingReasons.contains(reason) { return s }
        if detail.isEmpty { return s }
        let base = s.hasSuffix(".") ? String(s.dropLast()) : s
        return "\(base) (\(detail))"
    }
}

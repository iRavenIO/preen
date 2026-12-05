import Foundation

/// Words and figures for the memory screen. Where the command line has a
/// sentence (core/cmd/preen/memory.go) the same sentence is used, so the
/// window and the command line say the same thing. The engine decides every
/// state and reason; these only word them.
public enum MemoryText {
    /// How "used" and "cached files" are worked out, as the command line says it.
    public static let formulas = "Used is app memory plus system memory plus compressed memory. Cached files are kept so apps open faster, and macOS gives them back when an app needs the room. These figures are worked out by Preen and may differ a little from Apple's."

    /// The line that goes with every figure of a free.
    public static let temporary = "This is temporary: macOS fills the cache again as you work."

    /// What Free up says when the engine is not an administrator's. The
    /// window cannot do it yet; the command line can.
    public static let needsAdmin = "Freeing memory needs an administrator. For now, run this command in Terminal:"

    /// The command that frees memory, for the Copy Command button.
    public static func freeCommand(enginePath: String? = nil) -> String { EngineCommand.sudo("memory free", enginePath: enginePath) }

    /// The tooltip of Free up.
    /// The status line of the loading state on the first open.
    public static let reading = "Reading the memory…"
    public static let freeHelp = "Empties the file cache. It needs an administrator, so Preen shows the command to run."

    /// The line under the waiting title of a quit.
    public static func waitingDetail(force: Bool) -> String {
        force ? "The app is being forced to end. This takes a few seconds."
              : "It may be asking to save. Preen waits up to ten seconds."
    }

    public static let outOfDate = "The list was out of date, so nothing was asked of any app. It has been refreshed: choose the app again."

    /// A row that uses more than this share of installed memory is marked.
    public static let heavyShare = 0.2

    /// Memory counted in binary units, as Activity Monitor does, and labelled
    /// with the plain unit names: 16 GB is the 16 GB the machine is sold with.
    /// The same figures as `preen memory`.
    public static func size(_ n: UInt64) -> String {
        if n < 1024 { return "\(n) B" }
        var f = Double(n)
        for u in ["KB", "MB", "GB", "TB"] {
            f /= 1024
            if f < 1024 || u == "TB" { return String(format: "%.1f %@", f, u) }
        }
        return ""
    }

    public static func share(_ s: Double) -> String { String(format: "%.1f%%", s * 100) }

    public static func isHeavy(_ row: MemoryRow) -> Bool { row.share > heavyShare }

    /// The pressure in words.
    public static func pressure(_ p: String) -> String {
        switch p {
        case "normal": "Normal"
        case "warning": "Warning"
        case "critical": "Critical"
        case "": "Unknown"
        default: p
        }
    }

    /// Why a row has no Quit, in words. The command line says the same.
    public static func whyNot(_ why: String) -> String {
        switch why {
        case "not-an-app": "Not an app"
        case "background": "Background program"
        case "system": "System app"
        case "preen": "Part of Preen"
        case "other-user": "Belongs to another user"
        case "helper-only": "Only a helper of the app is running"
        case "unknown", "": "Preen cannot check it"
        default: why
        }
    }

    /// The name alone: the app ID belongs in a tooltip, not in a sentence.
    public static func label(name: String, bundleID: String) -> String {
        name
    }

    public static func quitTitle(_ name: String) -> String { "Quit \(name)?" }
    public static let quitDetail = "It may ask you to save."

    public static func forceTitle(_ name: String) -> String { "Force Quit \(name)?" }
    public static let forceDetail = "Unsaved work in it is lost and Preen cannot bring it back. It is ended at once and gets no chance to save."

    /// The unread count as the command line words it.
    public static func unread(_ n: Int) -> String {
        "\(n) \(n == 1 ? "process" : "processes") could not be read, so they are not listed."
    }

    private static let alreadySaid = "the app is still running"

    /// The words for a reason of Memory (a quit or a free). A code is never shown.
    public static let reasonSentences: [String: String] = [
        "not-quittable": "Preen does not quit this one.",
        "stale": "The list was out of date.",
        "changed": "It is not the app that was listed any more.",
        "force-not-allowed": "Force Quit is offered only after a normal quit did not work.",
        "busy": "A quit of it is already under way.",
        "already-gone": "It was already closed.",
        "not-sent": "macOS took no request for this app.",
        "request-error": "The request to quit could not be sent.",
        "cancelled": "The request was stopped before it finished.",
        "unverified": "Preen could not tell afterwards whether it quit.",
        "log-failed": "Preen could not write its log, so nothing was asked.",
        "needs-root": "It needs an administrator.",
        "tool-untrusted": "The tool that empties the cache did not pass Preen's checks, so it was not run.",
        "no-identity": "Preen could not tell who is using this Mac, so nothing was run.",
        "run-error": "The tool could not be started.",
        "timeout": "The tool took too long and was stopped.",
        "exit-status": "The tool ended with an error.",
    ]

    /// A reason in words, with the engine's remark when that is a sentence.
    public static func reasonWords(_ reason: String, detail: String = "") -> String {
        let base = reasonSentences[reason] ?? ResultText.unknownReason
        return ResultText.isSentence(detail) ? "\(base) \(ResultText.sentence(fromDetail: detail))" : base
    }

    /// The outcome of a quit in plain sentences.
    public static func quitOutcome(_ q: QuitDoneEvent, label: String) -> String {
        let verb = q.force ? "force quit" : "quit"
        switch q.state {
        case "quit": return q.force ? "\(label) was ended." : "\(label) quit."
        case "still-running":
            // The engine's detail starts by saying the app is still running; the
            // sentence says that once.
            var rest = q.detail
            if rest.hasPrefix(alreadySaid) { rest.removeFirst(alreadySaid.count) }
            if rest.hasPrefix("; ") { rest.removeFirst(2) }
            return rest.isEmpty ? "\(label) is still open after the request to \(verb)."
                                : "\(label) is still open after the request to \(verb): \(rest)."
        case "gone": return "\(label) was no longer open, so nothing was asked."
        case "refused": return "\(label) did not \(verb). \(reasonWords(q.reason, detail: q.detail))"
        default: return "\(label) did not \(verb). \(reasonWords(q.reason, detail: q.detail))"
        }
    }

    /// The outcome of a free in plain sentences.
    public static func freeOutcome(_ f: FreeDoneEvent) -> String {
        if f.state == "done" {
            return f.before == nil || f.after == nil
                ? "The file cache was emptied. The memory figures before and after could not be read."
                : "The file cache was emptied."
        }
        return "The file cache was not emptied. \(reasonWords(f.reason, detail: f.detail))"
    }
}

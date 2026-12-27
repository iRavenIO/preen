import Foundation

/// Words and figures for the memory screen. Where the command line has a
/// sentence (core/cmd/preen/memory.go) the same sentence is used, so the
/// window and the command line say the same thing. The engine decides every
/// state and reason; these only word them.
public enum MemoryText {
    /// A read that ended with no answer and no error.
    public static let unread = "Memory could not be read. Try again."

    /// How "used" and "cached files" are worked out, as the command line says it.
    public static let formulas = "Used is app memory plus system memory plus compressed memory. Cached files are kept so apps open faster, and macOS gives them back when an app needs the room. These figures are worked out by Preen and may differ a little from Apple's."

    /// The line that goes with every figure of a free.
    public static let temporary = "This is temporary: macOS fills the cache again as you work."

    /// What Free up says when the engine is not an administrator's.
    public static let needsAdmin = "Freeing memory needs an administrator."
    /// Opens the command for Terminal.
    public static let useTerminal = "Use Terminal Instead"

    /// The part of the memory no figure names; nil when it is too small to see or when the figure of "Free" holds it.
    public static func other(_ s: MemoryStats) -> UInt64? {
        guard s.free < 1000 << 20 else { return nil }
        let named = [s.app, s.wired, s.compressed, s.cached, s.free].reduce(0, +)
        guard s.installed > named, s.installed - named >= 100 << 20 else { return nil }
        return s.installed - named
    }

    /// What the bar draws as free: with 1000 MB or more its figure holds what no other part names.
    public static func freeBytes(_ s: MemoryStats) -> UInt64 {
        guard s.free >= 1000 << 20 else { return s.free }
        let taken = [s.app, s.wired, s.compressed, s.cached].reduce(0, +)
        return s.installed > taken ? s.installed - taken : s.free
    }

    /// The command that frees memory, for the Copy Command button.
    public static func freeCommand(enginePath: String? = nil) -> String { EngineCommand.sudo("memory free", enginePath: enginePath) }

    /// The status line of the loading state on the first open.
    public static let reading = "Reading the memory…"
    /// The tooltip of Free up.
    public static let freeHelp = "Empties the file cache. It needs an administrator."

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
    /// The same bytes as `preen memory` counts.
    /// From 1000 of a unit on the next one is used, with one decimal from GB on and none below: "1.0 GB", "328 MB".
    public static func size(_ n: UInt64) -> String {
        let units = ["B", "KB", "MB", "GB", "TB"]
        var f = Double(n), u = 0
        while u < units.count - 1, f.rounded() >= 1000 { f /= 1024; u += 1 }
        return String(format: u >= 3 ? "%.1f %@" : "%.0f %@", f, units[u])
    }

    /// A part of a whole in one unit, the whole's: "0.5 GB of 1.9 GB".
    public static func size(_ part: UInt64, of whole: UInt64) -> String {
        let all = size(whole)
        guard part > 0, whole >= oneGB, all.hasSuffix(" GB") else { return "\(size(part)) of \(all)" }
        return "\(String(format: "%.1f GB", Double(part) / Double(oneGB))) of \(all)"
    }

    private static let oneGB: UInt64 = 1 << 30

    /// The figure of "Free". It is worked out from the figures shown, so that the parts add up to the total in the
    /// title. When that is further from the engine's reading than rounding explains, the reading is shown.
    public static func free(_ s: MemoryStats) -> String {
        guard s.free >= 1000 << 20 else { return size(s.free) }
        func shown(_ n: UInt64) -> Double {
            let g = Double(n) / Double(oneGB)
            return size(n).hasSuffix(" GB") ? (g * 10).rounded() / 10 : g
        }
        let left = [s.app, s.wired, s.compressed, s.cached].reduce(shown(s.installed)) { $0 - shown($1) }
        guard abs(left - Double(s.free) / Double(oneGB)) <= 0.3 else { return size(s.free) }
        return String(format: "%.1f GB", left)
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
    public static func label(name: String) -> String {
        DisplayText.safe(name)
    }

    /// What a quit would give back, said once above the list.
    public static let quitFrees = "Quitting an app frees about what it uses."

    /// What the row says after a quit. The free figure is the engine's own reading.
    public static func rowResult(state: String, free: UInt64?) -> String? {
        switch state {
        case "quit": free.map { "Quit. \(size($0)) is free now." } ?? "Quit."
        case "still-running": "It did not quit."
        default: nil
        }
    }

    public static let searchPrompt = "Search apps"
    public static let noMatch = "No app matches the search."

    public static func quitTitle(_ name: String) -> String { "Quit \(name)?" }
    public static let quitDetail = "It may ask you to save."

    public static func forceTitle(_ name: String) -> String { "Force Quit \(name)?" }
    public static let forceDetail = "Unsaved work in it is lost and Preen cannot bring it back. It is ended at once and gets no chance to save."

    /// The unread count as the command line words it.
    public static func unread(_ n: Int) -> String {
        n == 1 ? "1 process could not be read, so it is not listed."
            : "\(n) processes could not be read, so they are not listed."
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
            let open = q.force ? "\(label) is still open after the request to force quit." : "\(label) is still open."
            return rest.isEmpty ? open : "\(open) \(rest.prefix(1).uppercased() + rest.dropFirst())."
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

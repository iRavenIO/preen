import Foundation

/// Words and figures for the memory screen. Where the command line has a
/// sentence (core/cmd/preen/memory.go) the same sentence is used, so the
/// window and the command line say the same thing. The engine decides every
/// state and reason; these only word them.
public enum MemoryText {
    /// How "used" and "cached files" are worked out, as the command line says it.
    public static let formulas = "\"Used\" is app memory + wired + compressed; \"cached files\" is file-backed + purgeable memory. "
        + "They are worked out from the kernel's page counts, not taken from Apple's definitions."

    /// The line that goes with every figure of a free.
    public static let temporary = "This is temporary: macOS fills the cache again as you work."

    /// What Free up says when the engine is not an administrator's. The
    /// window cannot do it yet; the command line can.
    public static let needsAdmin = "Emptying the file cache needs an administrator. Today the command sudo preen memory free does it."

    /// The tooltip of Free up.
    public static let freeHelp = "Emptying the file cache needs an administrator. Today the command sudo preen memory free does it."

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
        case "not-an-app": "not an app"
        case "background": "background program"
        case "system": "system app"
        case "preen": "part of Preen or what runs it"
        case "other-user": "belongs to another user"
        case "helper-only": "the app itself is not running; only a helper of it is"
        case "unknown", "": "cannot be checked"
        default: why
        }
    }

    /// "Name (bundle id)", or the name alone.
    public static func label(name: String, bundleID: String) -> String {
        bundleID.isEmpty ? name : "\(name) (\(bundleID))"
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

    /// The outcome of a quit, in the command line's sentences.
    public static func quitOutcome(_ q: QuitDoneEvent, label: String) -> String {
        let verb = q.force ? "force quit" : "quit"
        switch q.state {
        case "quit": return "\(label) ended after the request to \(verb)."
        case "still-running":
            // The engine's detail starts by saying the app is still running; the
            // sentence says that once.
            var rest = q.detail
            if rest.hasPrefix(alreadySaid) { rest.removeFirst(alreadySaid.count) }
            if rest.hasPrefix("; ") { rest.removeFirst(2) }
            return rest.isEmpty ? "\(label) is still running after the request to \(verb)."
                                : "\(label) is still running after the request to \(verb): \(rest)."
        case "gone": return "\(label) was no longer running; nothing was asked."
        case "refused": return "The request to \(verb) \(label) was refused (\(q.reason)): \(q.detail)."
        default: return "The request to \(verb) \(label) failed (\(q.reason)): \(q.detail)."
        }
    }

    /// The outcome of a free, in the command line's sentences.
    public static func freeOutcome(_ f: FreeDoneEvent) -> String {
        if f.state == "done" {
            return f.before == nil || f.after == nil
                ? "The file cache was emptied. The memory figures before and after could not be read."
                : "The file cache was emptied."
        }
        return "The file cache was not emptied (\(f.reason)): \(f.detail)"
    }
}

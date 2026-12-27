import Foundation

/// The words of the Activity page of the Agents section. Every text an agent wrote is data: it goes through
/// `oneLine` or `DisplayText`, and the view draws it verbatim.
public enum AgentLogText {
    public static let sectionName = "Agents"
    public static let activityPage = "Activity"
    public static let filesPage = "Files and Access"
    public static func filesPage(toLookAt: Int) -> String { toLookAt > 0 ? "\(filesPage) (\(toLookAt))" : filesPage }
    public static let pages = "Pages"

    // The start page.
    public static let startTitle = "Agent activity"
    public static let startLine = "Preen reads the session files of the AI agents on this Mac and keeps a record of "
        + "what they did: commands, files, tools, and in the choice Everything also requests, answers and outputs. "
        + "Secrets that Preen recognises are masked. The record stays on this Mac, readable by you only, for 30 days "
        + "and at most 1 GB. It starts with the last 7 days."
    public static let everything = "Everything"
    public static let actionsOnly = "Actions only"
    public static let turnOn = "Turn On"
    public static let kept = "The record from before is still on this Mac."
    public static let damaged = "The setting of the record could not be read, so it is off."
    public static func readableLine(_ agents: [String]) -> String {
        agents.isEmpty ? "" : "Preen can read: " + agents.map { DisplayText.safe($0) }.joined(separator: ", ") + "."
    }

    // The page with the record on.
    public static let reading = "Reading what the agents did"
    public static let noAnswer = "Preen's helper did not answer."
    /// For a request to the engine whose answer could not be read, or an error without a sentence.
    public static let engineNoAnswer = "Preen got no answer from the engine."
    public static let tryAgain = "Try Again"
    public static let gone = "Preen's helper stopped."
    public static let restart = "Restart"
    public static let busy = "Another Preen on this Mac is recording right now."
    public static let diskFull = "The disk is nearly full, so nothing new is recorded."
    public static let logFull = "Today alone has reached the size limit, so nothing more is recorded today."
    public static let footnote = "An agent runs with your rights, so it can change its own files and this record."
    public static let working = "Working now"
    public static let unused = "Not used in the last 30 days"

    public static let menu = "Record"
    public static let toActions = "Change to Actions Only"
    public static let toEverything = "Change to Everything"
    public static let turnOff = "Turn Off (the record stays)"
    public static let clear = "Clear Log…"

    public static let cancel = "Cancel"
    public static let clearButton = "Clear"
    public static func clearQuestion(since: Date?, size: Int64) -> String {
        "Clear the record of the agents? This removes every action" + (since.map { " since \(day($0))" } ?? "")
            + ", with the requests, answers and outputs, \(amount(size)) in all. The session files of the agents stay. "
            + "This cannot be undone."
    }
    public static let toActionsQuestion = "Change to Actions only? The limit drops to 200 MB, and the oldest days "
        + "beyond it are removed. Requests, answers and outputs are no longer recorded."
    public static let changeButton = "Change"
    /// The reason line of the owner check.
    public static let clearReason = "clear the record of the agents"

    /// Sizes in the units of the engine's limits: 1 GB is 1024 MB.
    public static func amount(_ bytes: Int64) -> String {
        let b = max(0, bytes)
        if b >= 1 << 30 { return String(format: "%.1f GB", Double(b) / Double(1 << 30)).replacingOccurrences(of: ".0 GB", with: " GB") }
        if b >= 1 << 20 { return "\(b >> 20) MB" }
        if b >= 1 << 10 { return "\(b >> 10) KB" }
        return b == 1 ? "1 byte" : "\(b) bytes"
    }

    public static func day(_ d: Date) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_GB"); f.dateFormat = "d MMMM"
        return f.string(from: d)
    }

    public static func stateLine(since: Date?, size: Int64, limit: Int64, keep: String) -> String {
        let on = since.map { "On since \(day($0))." } ?? "On."
        let what = keep == AgentLogKeep.actions.rawValue ? " Actions only." : ""
        return "\(on) \(amount(size)) of \(amount(limit)).\(what)"
    }

    public static func progress(agent: String, done: Int64, total: Int64) -> String {
        let share = total > 0 ? Int(min(100, max(0, done * 100 / total))) : 0
        return "Reading \(DisplayText.safe(agent)): \(share)%"
    }

    public static func ago(_ d: Date, now: Date) -> String {
        let s = max(0, now.timeIntervalSince(d))
        if s < 60 { return "just now" }
        if s < 3600 { return count(Int(s / 60), "minute") + " ago" }
        if s < 86_400 { return count(Int(s / 3600), "hour") + " ago" }
        return count(Int(s / 86_400), "day") + " ago"
    }

    private static func count(_ n: Int, _ word: String) -> String { "\(n) \(word)\(n == 1 ? "" : "s")" }

    public static func today(_ n: Int) -> String { n == 0 ? "No action today" : count(n, "action") + " today" }
    public static func needLook(_ n: Int) -> String { n == 1 ? "1 needs a look" : "\(n) need a look" }
    public static func high(_ n: Int) -> String { "\(n) high risk" }
    public static func unreadable(_ n: Int) -> String { count(n, "file") + " could not be read" }

    /// The most characters of an agent's text on one line.
    public static let lineLimit = 200

    /// An agent's text on one line: only the ends of a very long one are kept before anything else reads it.
    public static func oneLine(_ s: String, limit: Int = lineLimit) -> String {
        var t = s
        if t.utf8.count > 8 * limit {
            let head = String(t.unicodeScalars.prefix(2 * limit))
            let tail = String(String.UnicodeScalarView(t.unicodeScalars.suffix(2 * limit)))
            t = head + "…" + tail
        }
        t = String(String.UnicodeScalarView(t.unicodeScalars.map { $0 == "\n" || $0 == "\t" || $0 == "\r" ? " " : $0 }))
        return DisplayText.path(t, limit: limit)
    }

    /// The symbol and the spoken word of a kind of action. A kind this app does not know is "other".
    public static func kind(_ k: String) -> (symbol: String, word: String) {
        switch k {
        case "command": ("terminal", "Command")
        case "file_read": ("doc.text", "File read")
        case "file_change": ("square.and.pencil", "File change")
        case "web": ("globe", "Web")
        case "tool_server": ("server.rack", "Tool server")
        case "helper_agent": ("arrow.triangle.branch", "Helper agent")
        case "question": ("questionmark.circle", "Question")
        default: ("circle.dashed", "Action")
        }
    }
}

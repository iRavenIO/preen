import Foundation

/// The words of the pages Sessions and Timeline. Texts of agents are data: the views draw them verbatim.
extension AgentLogText {
    public static let sessionsPage = "Sessions"
    public static let timelinePage = "Timeline"
    public static let loading = "Loading"
    public static let logOff = "The record of the agents is off."
    public static let noSessions = "No session is recorded yet."
    public static let noSessionsForFilter = "No session for this filter."
    public static let noSteps = "This session has no step."
    public static let noStepsForFilter = "No step for this filter."
    public static let cleared = "The log was cleared."
    public static let runGone = "This session is not in the log any more."
    public static let helpersCut = "Only the first 1,000 helpers are counted."
    public static let searchCut = "The search ran out of time, so older steps can be missing."
    public static let notRecorded = "Not recorded by this agent"
    public static let beforeFirst = "Before the first request"
    public static let showAll = "Show All"
    public static let selectRequest = "Select Request"
    /// The one menu that holds the choices of the lanes in a low window.
    public static let lanesMenu = "Lanes"

    public static let sessionsLine = "Every run of an agent on this Mac, newest first. Costs are at API prices."
    public static let search = "Search"
    public static let searchSession = "Search in this session"
    public static let allAgents = "All Agents"
    public static let allProjects = "All Projects"
    public static let needsALook = "Needs a look"
    public static let highRisk = "High risk"
    public static let redMarks = "Failed or risky"
    public static let open = "Open"
    public static let allKinds = "All Kinds"
    public static let failedOnly = "Failed Only"
    public static let withHelpers = "Helpers"
    public static let newestFirst = "Newest first"
    public static let dragHint = "Drag over the lanes to choose a span"
    public static let zoomIn = "Zoom In"
    public static let zoomOut = "Zoom Out"
    public static let fit = "Fit"
    public static let openSession = "Open the Session"
    public static let showSessions = "Show Its Sessions"
    public static let previousStep = "Previous"
    public static let nextStep = "Next"
    public static let close = "Close"
    public static let copy = "Copy"
    public static let older = "Reading older steps"
    public static let commandTitle = "Command"
    public static let textTitle = "Text"
    public static let moreTitle = "Details"
    public static let outputTitle = "Output"
    public static let changeTitle = "Change"
    public static let reasonTitle = "Why it needs a look"
    public static let masked = "Secrets that Preen recognises are masked."
    public static func cutText(_ bytes: Int64) -> String { "This text is cut. In full it is \(amount(bytes))." }
    public static func moreChanges(_ n: Int) -> String { counted(n, "more file") + " not shown" }
    public static func requestNumber(_ n: Int) -> String { "Request \(n)" }
    public static func marksCount(_ n: Int) -> String { counted(n, "mark") }
    public static func tokenCount(_ t: String) -> String { t + " tokens" }
    public static func stepBy(_ by: String) -> String {
        switch by {
        case "both": "The agent's file and macOS"
        case "macos", "system": "macOS"
        default: "The agent's file"
        }
    }

    public static func state(working isWorking: Bool, paused: Bool = false) -> String {
        paused ? AgentControlText.paused : isWorking ? working : "Ended"
    }

    public static func timeFilter(_ t: AgentTimeFilter) -> String {
        switch t {
        case .hour: "Last hour"
        case .today: "Today"
        case .week: "7 days"
        case .month: "30 days"
        case .all: "All"
        }
    }

    public static func axis(_ a: LaneAxis) -> String {
        switch a {
        case .time: "Time"
        case .requests: "Requests"
        case .calls: "Model calls"
        }
    }

    public static func lane(_ l: LaneKind) -> String {
        switch l {
        case .requests: "Requests"
        case .model: "Model"
        case .commands: "Commands"
        case .files: "Files"
        case .web: "Web"
        case .servers: "Tool servers"
        case .helpers: "Helpers"
        case .look: "Look"
        }
    }

    public static func stepKind(_ k: String) -> String {
        switch k {
        case "request": "You"
        case "answer": "Answer"
        case "thought": "Thought"
        case "command": "Command"
        case "file_read": "Read"
        case "file_change": "Change"
        case "web": "Web"
        case "tool_server": "Tool"
        case "helper_agent", "helper": "Helper"
        case "question": "Question"
        case "model": "Model call"
        default: "Action"
        }
    }

    // MARK: Numbers

    private static func whole(_ seconds: TimeInterval) -> Int { seconds.isFinite ? Int(min(1e9, max(0, seconds))) : 0 }

    /// "14s", "2m 08s", "2h 14m".
    public static func duration(_ seconds: TimeInterval) -> String {
        if seconds > 0, seconds < 1 { return "under 1s" }
        let s = whole(seconds)
        if s >= 3600 { return "\(s / 3600)h \(two(s % 3600 / 60))m" }
        if s >= 60 { return "\(s / 60)m \(two(s % 60))s" }
        return "\(s)s"
    }

    private static func two(_ n: Int) -> String { n < 10 ? "0\(n)" : "\(n)" }

    public static func idle(_ seconds: TimeInterval) -> String { "idle " + duration(seconds) }

    /// "14 seconds", "2 minutes 8 seconds", for VoiceOver.
    public static func spokenDuration(_ seconds: TimeInterval) -> String {
        if seconds > 0, seconds < 1 { return "under 1 second" }
        let s = whole(seconds)
        func n(_ v: Int, _ w: String) -> String { "\(v) \(w)\(v == 1 ? "" : "s")" }
        if s >= 3600 { return n(s / 3600, "hour") + " " + n(s % 3600 / 60, "minute") }
        if s >= 60 { return n(s / 60, "minute") + " " + n(s % 60, "second") }
        return n(s, "second")
    }

    /// "836.5K".
    public static func tokens(_ n: Int) -> String {
        func short(_ v: Double, _ unit: String) -> String {
            String(format: "%.1f", v).replacingOccurrences(of: ".0", with: "") + unit
        }
        if n < 1000 { return "\(max(0, n))" }
        if n < 999_950 { return short(Double(n) / 1e3, "K") }
        if n < 999_950_000 { return short(Double(n) / 1e6, "M") }
        return short(Double(n) / 1e9, "B")
    }

    /// "$4.37 at API prices".
    public static func cost(_ dollars: Double) -> String {
        let d = dollars.isFinite ? max(0, dollars) : 0
        if d > 0, d < 0.01 { return "under $0.01 at API prices" }
        return String(format: "$%.2f at API prices", d)
    }

    public static func pricesRead(_ day: String) -> String { day.isEmpty ? "" : "Prices read on \(oneLine(day))." }

    private static func counted(_ n: Int, _ word: String) -> String { "\(n) \(word)\(n == 1 ? "" : "s")" }
    public static func actions(_ n: Int) -> String { counted(n, "action") }
    public static func requests(_ n: Int) -> String { counted(n, "request") }
    public static func modelCalls(_ n: Int) -> String { counted(n, "model call") }
    public static func helpers(_ n: Int) -> String { counted(n, "helper") }
    public static func failedCount(_ n: Int) -> String { "\(n) failed" }
    public static func newSteps(_ n: Int) -> String { counted(n, "new step") }
    public static let manyNewSteps = "Many new steps"
    public static func withoutTime(_ n: Int) -> String { "\(n) without a time" }
    public static func joined(_ n: Int) -> String { "\(n) joined" }

    /// "10:51:40", with the day when `date` is set.
    public static func clock(_ d: Date, date: Bool = false, timeZone: TimeZone = .current) -> String {
        // Not a formatter for the time alone: a list makes one for every line it draws, which takes too long.
        if !date {
            var calendar = Calendar(identifier: .gregorian)
            calendar.timeZone = timeZone
            let c = calendar.dateComponents([.hour, .minute, .second], from: d)
            return "\(two(c.hour ?? 0)):\(two(c.minute ?? 0)):\(two(c.second ?? 0))"
        }
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_GB"); f.timeZone = timeZone
        f.dateFormat = "d MMM HH:mm"
        return f.string(from: d)
    }

    /// "24 December 2026, 08:35", for the head of a session.
    public static func dayAndTime(_ d: Date, timeZone: TimeZone = .current) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_GB"); f.timeZone = timeZone
        f.dateFormat = "d MMMM yyyy, HH:mm"
        return f.string(from: d)
    }

    /// "24 December 2026, 10:51:40", for the details of one step.
    public static func moment(_ d: Date, timeZone: TimeZone = .current) -> String {
        "\(dayAndTime(d, timeZone: timeZone)):\(clock(d, timeZone: timeZone).suffix(2))"
    }

    /// "10:51:40 to 10:52:20 (40s)".
    public static func span(_ s: AgentLogSpan, timeZone: TimeZone = .current) -> String {
        let long = s.to.timeIntervalSince(s.from) >= 86_400
        return "\(clock(s.from, date: long, timeZone: timeZone)) to \(clock(s.to, date: long, timeZone: timeZone))"
            + " (\(duration(s.to.timeIntervalSince(s.from))))"
    }

    /// "Command, npm test, failed, 14 seconds". The marks hold no text; `text` is the step's line when known.
    public static func markWords(_ mark: LaneMark, text: String = "", seconds: TimeInterval?) -> String {
        var words: [String] = []
        if mark.lane == .look { words.append("Needs a look") }
        words.append(mark.lane == .requests ? "Request" : stepKind(mark.kind))
        if !text.isEmpty { words.append(line(text)) }
        if mark.count > 1 { words.append(joined(mark.count)) }
        if mark.high { words.append("high") }
        if mark.failed { words.append("failed") }
        if mark.open { words.append("running") }
        if mark.start == nil && mark.end == nil { words.append("without a time") }
        if let seconds { words.append(spokenDuration(seconds)) }
        return words.joined(separator: ", ")
    }

    // MARK: Texts of agents

    private static func hidden(_ u: Unicode.Scalar) -> Bool {
        u.value == 0x200E || u.value == 0x200F || u.value == 0x061C || DisplayText.isUnsafe(u)
    }

    /// One line for a list: control and direction characters are taken out, and the middle of a long one.
    public static func line(_ s: String, limit: Int = lineLimit) -> String {
        var t = s
        if t.utf8.count > 8 * limit {
            t = String(t.unicodeScalars.prefix(2 * limit)) + "…"
                + String(String.UnicodeScalarView(t.unicodeScalars.suffix(2 * limit)))
        }
        var out = String.UnicodeScalarView()
        for u in t.unicodeScalars {
            if u == "\n" || u == "\r" || u == "\t" { out.append(" ") } else if !hidden(u) { out.append(u) }
        }
        return DisplayText.path(String(out), limit: limit)
    }

    /// A whole text for the details: lines and tabs stay, the other control and direction characters go.
    public static func block(_ s: String) -> String {
        var out = String.UnicodeScalarView()
        for u in s.unicodeScalars where u == "\n" || u == "\t" || !hidden(u) { out.append(u) }
        return String(out)
    }
}

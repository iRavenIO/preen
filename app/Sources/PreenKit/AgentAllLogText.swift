import Foundation

/// The words of the page Log. Texts of agents are data: the views draw them verbatim.
extension AgentLogText {
    public static let logPage = "Log"
    public static let logPageLine = "Every action of every agent on this Mac, newest first."
    public static let alsoInOutputs = "Also in outputs"
    public static let atATime = "At a time"
    public static let atATimeField = "Date and time"
    public static let allResults = "All Results"
    public static let clearFilters = "Clear Filters"
    /// The one button of the four filters on a narrow page.
    public static func filterMenu(_ chosen: Int) -> String { chosen == 0 ? "Filter" : "Filter (\(chosen))" }
    public static let noActions = "No action is recorded yet."
    public static let noActionsForFilter = "No action for this filter."
    public static let noAgents = "No agent is found on this Mac."
    public static let searchRanOut = "The search ran out of time. Narrow it to see more."
    public static let narrowForOlder = "Narrow the filter to see older actions."
    public static let manyNewActions = "Many new actions"
    public static let refused = "Refused"
    public static let showOlder = "Search Older Actions"
    public static let showInTimeline = "Show in Timeline"
    public static let showLog = "Show Log"
    public static let save = "Save"
    public static let saveAsText = "As Text"
    public static let saveAsJSON = "As JSON Lines"
    public static let saveMasked = "Private values stay masked."

    public static func newActions(_ n: Int) -> String { n == 1 ? "1 new action" : "\(n) new actions" }

    public static func unreadableLines(_ n: Int) -> String {
        n == 1 ? "1 line of the record could not be read." : "\(n) lines of the record could not be read."
    }

    /// The engine's word for a result, as the menu says it.
    public static func resultName(_ r: String) -> String {
        switch r {
        case "open": "Running"
        case "failed": "Failed"
        case "refused": refused
        default: "Done"
        }
    }

    public static func around(_ a: AgentLogAround) -> String {
        switch a {
        case .quarter: "15 minutes"
        case .hour: "1 hour"
        case .three: "3 hours"
        }
    }

    /// "Today", "Yesterday", "21 December" or "21 December 2025"; `day` is the start of a day of `calendar`.
    public static func dayHeading(_ day: Date, now: Date, calendar: Calendar) -> String {
        if calendar.isDate(day, inSameDayAs: now) { return "Today" }
        if let before = calendar.date(byAdding: .day, value: -1, to: now), calendar.isDate(day, inSameDayAs: before) {
            return "Yesterday"
        }
        // An action with no start is kept under the earliest date.
        if day <= calendar.startOfDay(for: .distantPast) { return "Without a time" }
        return DateText.day(day, now: now, timeZone: calendar.timeZone)
    }

    /// "Agents log 2026-12-24.txt".
    public static func logFileName(_ d: Date, format: String, calendar: Calendar) -> String {
        let c = calendar.dateComponents([.year, .month, .day], from: d)
        return String(format: "Agents log %04d-%02d-%02d.", c.year ?? 0, c.month ?? 0, c.day ?? 0)
            + (format == "json" ? "jsonl" : "txt")
    }

    /// "Saved 1,204 actions to log.txt."
    public static func saved(_ count: Int, to path: String) -> String {
        let f = NumberFormatter()
        f.locale = Locale(identifier: "en_GB"); f.numberStyle = .decimal
        let n = f.string(from: NSNumber(value: count)) ?? "\(count)"
        return "Saved \(n) \(count == 1 ? "action" : "actions") to \(line((path as NSString).lastPathComponent))."
    }
}

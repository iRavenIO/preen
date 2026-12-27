import Foundation

/// The words of the pages Tokens and Files. Names and texts of agents are data: the views draw them verbatim.
extension AgentLogText {
    public static let tokensPage = "Tokens"
    public static let notRecordedMore = "What it did stands on the other tabs."
    public static let filesTab = "Files"
    public static let changedOnly = "Changed Only"
    public static let notInTheLogOnly = "Not in the Log"

    public static func changedBy(_ program: String) -> String {
        program.isEmpty ? "Changed by a program, not in the agent's log"
            : "Changed by \(line(program, limit: 80)), not in the agent's log"
    }
    /// A folder whose files are only counted. The number is of changes, as one file can change more than once.
    public static func countedFolder(_ name: String, _ changes: Int) -> String {
        let n = changes.formatted(.number.locale(Locale(identifier: "en_US")))
        return "\(name), \(n) \(changes == 1 ? "change" : "changes")"
    }
    public static let searchFiles = "Search files"
    public static let outsideProject = "Outside the project"
    public static let noFiles = "This session read and changed no files."
    public static let noFilesInSpan = "No file was read or changed in this time."
    public static let noFilesForFilter = "No file for this search."
    public static let filesCut = "Only the 5,000 files with the most changes are shown."
    public static let removeFileFilter = "Show the steps of every file"

    public static let sessionTokens = "Tokens of the session"
    public static let modelsTitle = "Models"
    public static let byRequest = "By request"
    public static let helpersTitle = "Helpers"
    public static let contextTitle = "Context"
    public static let contextExplained = "How full the context was at each call of the model. "
        + "Helpers have their own and are not in it."
    public static let compacted = "Compacted"
    public static let helperTitle = "Helper"
    public static let noTokensInSpan = "No model call in this time."
    public static let noContext = "No call of the model to draw."
    public static let noPrice = "no price known"
    public static let noPriceAtAll = "No price is known for these calls."
    public static let unpricedCalls = "Calls of a model without a known price are not counted."
    public static let costsAreAtAPIPrices = "Costs are at API prices."

    // MARK: Shares

    /// "94%"; "under 1%" for a little that is not nothing. Nil when there is nothing to take a share of.
    public static func percent(_ n: Int, of total: Int) -> String? {
        guard total > 0 else { return nil }
        let share = Double(max(0, n)) * 100 / Double(total)
        if share > 0, share < 1 { return "under 1%" }
        // Never "100%" while something else is left.
        if share > 99, share < 100 { return "99%" }
        return "\(Int(share.rounded()))%"
    }

    /// The share of what went into the model that was read from the cache. Output does not go in.
    public static func cacheShare(_ t: AgentLogTokens) -> String {
        percent(t.cacheRead, of: t.input + t.cacheRead + t.cacheWrite).map { "\($0) of the input was read from the cache." } ?? ""
    }

    public static func costLine(_ t: AgentLogTokens, pricesRead day: String) -> String {
        guard t.calls > t.unpriced else { return noPriceAtAll }
        let read = day.isEmpty ? "" : ", read on \(oneLine(day))"
        return cost(t.cost) + read + ". With a plan you do not pay this."
    }

    public static func moreHelpers(_ n: Int) -> String { n == 1 ? "1 more helper" : "\(n) more helpers" }
    public static func callCount(_ n: Int) -> String { n == 1 ? "1 call" : "\(n) calls" }

    // MARK: Files

    /// "3 reads · 2 changes".
    public static func fileCounts(reads: Int, changes: Int) -> String {
        var out: [String] = []
        if reads > 0 { out.append(reads == 1 ? "1 read" : "\(reads) reads") }
        if changes > 0 { out.append(changes == 1 ? "1 change" : "\(changes) changes") }
        return out.joined(separator: " · ")
    }

    /// "+12 −3" with a minus sign, and nothing when no line is known to have changed.
    public static func changedLines(added: Int, removed: Int, atLeast: Bool, changes: Int) -> String {
        guard changes > 0, added > 0 || removed > 0 else { return "" }
        return (atLeast ? "at least " : "") + "+\(added) \u{2212}\(removed)"
    }

    private static let months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]

    /// "08:41 to 08:56", with the days when they differ.
    public static func times(_ first: Date?, _ last: Date?, timeZone: TimeZone = .current) -> String {
        guard let a = first ?? last, let b = last ?? first else { return "" }
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        // Not a formatter: making one for every line of a long tree takes too long.
        let oneDay = calendar.isDate(a, inSameDayAs: b)
        func word(_ d: Date) -> String {
            let c = calendar.dateComponents([.day, .month, .hour, .minute], from: d)
            let time = String(format: "%02d:%02d", c.hour ?? 0, c.minute ?? 0)
            return oneDay ? time : "\(c.day ?? 0) \(months[((c.month ?? 1) - 1) % 12]) \(time)"
        }
        let from = word(a), to = word(b)
        return from == to ? from : "\(from) to \(to)"
    }

    // MARK: Context

    /// "Call 212, 08:51:02, 143K of 200K tokens (72%), model". Without a known window there is no share.
    public static func contextCall(_ number: Int, about: Bool, time: Date?, used: Int, window: Int, model: String,
                                   timeZone: TimeZone = .current) -> String {
        var words = [(about ? "About call " : "Call ") + "\(number)"]
        if let time { words.append(clock(time, timeZone: timeZone)) }
        if window > 0 {
            words.append("\(tokens(used)) of \(tokens(window)) tokens (\(percent(used, of: window) ?? ""))")
        } else {
            words.append(tokens(used) + " tokens")
        }
        if !model.isEmpty { words.append(line(model)) }
        return words.joined(separator: ", ")
    }

    public static func contextSummary(calls: Int, highest: Int, now: Int, compactions: Int) -> String {
        let times = compactions == 1 ? "compacted once" : compactions == 0 ? "never compacted"
            : "compacted \(compactions) times"
        return "\(modelCalls(calls)), highest \(tokens(highest)) tokens, now \(tokens(now)) tokens, \(times)"
    }
}
